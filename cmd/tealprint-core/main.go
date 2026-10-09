// Command tealprint-core runs the TealPrint core as a local service that
// manages one or more projects.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"tealprint/capabilities/builder/agent"
	"tealprint/capabilities/builder/claudecode"
	"tealprint/capabilities/llm/anthropic"
	"tealprint/capabilities/llm/openaicompat"
	"tealprint/capabilities/resolver/gocode"
	"tealprint/capabilities/secret/dpapi"
	"tealprint/capabilities/store/sqlite"
	"tealprint/internal/aiconfig"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/mcpserver"
	"tealprint/internal/policy"
	"tealprint/internal/project"
	"tealprint/internal/projectapi"
	"tealprint/internal/seed"
	"tealprint/internal/store"
	"tealprint/internal/versions"
)

// version is set at build time (-X main.version=...) for TealPrint's own builds.
var version = "dev"

func main() {
	// Claude Code's hooks run the core as their client: hand the tool call to
	// TealPrint and print its decision (see capabilities/builder/claudecode).
	if len(os.Args) > 1 && os.Args[1] == "builder-hook" {
		os.Exit(claudecode.RunHook(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	home := flag.String("home", defaultHome(), "TealPrint folder (project list, settings, project data)")
	addr := flag.String("addr", "127.0.0.1:7477", "listen address (loopback only)")
	selfRepo := flag.String("repo", "", "TealPrint's own source folder; registers it as a self-hosted project")
	syncBlueprint := flag.Bool("sync-blueprint", true, "bring self-hosted projects to the current blueprint at startup (keeps user settings)")
	parentPID := flag.Int("parent-pid", 0, "exit when this process exits (set by the desktop app)")
	check := flag.Bool("check", false, "verify that this build can read every project's event log, then exit")
	flag.Parse()

	if *check {
		return checkProjects(*home)
	}

	if host, _, err := net.SplitHostPort(*addr); err != nil || !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("refusing to listen on %q: only loopback addresses are allowed", *addr)
	}

	// The desktop app passes the user token through the environment so it never
	// touches the disk; standalone runs get a fresh one printed once.
	userToken := os.Getenv("TEALPRINT_USER_TOKEN")
	// Read once and gone: nothing this process starts (the builder's commands,
	// a project's tests) can find the user's token in its environment.
	os.Unsetenv("TEALPRINT_USER_TOKEN")
	if userToken == "" {
		userToken = api.NewToken()
		fmt.Printf("user token: %s\n", userToken)
	}

	reg, err := project.OpenRegistry(*home)
	if err != nil {
		return err
	}
	if *selfRepo != "" {
		if err := registerSelf(reg, *home, *selfRepo); err != nil {
			return err
		}
		// Builds of the next version start from this folder (spec 14).
		if _, err := versions.Update(*home, func(s *versions.State) error { s.Repo = *selfRepo; return nil }); err != nil {
			return err
		}
	}

	manager := project.NewManager(reg,
		func(dir string) (store.Store, error) { return sqlite.Open(dir) },
		func(ctx context.Context, rt *project.Runtime) error {
			rt.Engine.SetGuard(policy.Guard) // who may decide what (spec 5)
			if !rt.Info.SelfHost || !*syncBlueprint {
				return nil
			}
			var cmds []engine.Command
			rt.Projection.Read(func(g *graph.Graph, _ int64) { cmds = seed.Plan(g) })
			if len(cmds) == 0 {
				return nil
			}
			if _, err := rt.Engine.Execute(ctx, events.ActorSeed, cmds); err != nil {
				return fmt.Errorf("sync blueprint: %w", err)
			}
			log.Printf("%s: blueprint synced (%d changes)", rt.Info.Name, len(cmds))
			return nil
		})
	defer manager.Close()

	ctx := context.Background()
	for _, p := range reg.List() {
		if _, err := manager.Runtime(ctx, p.ID); err != nil {
			return err // refuse to start on a broken project rather than serve wrong state
		}
	}

	gateway, err := llm.NewGateway(filepath.Join(*home, "llm.json"), dpapi.New(filepath.Join(*home, "secrets")), anthropic.New(), openaicompat.New())
	if err != nil {
		return err
	}

	server := api.New(projects{manager}, userToken)
	aiconfig.Mount(server, gateway)

	buildProject := func(ctx context.Context, id string) (build.Project, error) {
		rt, err := manager.Runtime(ctx, id)
		if err != nil {
			return build.Project{}, err
		}
		root, opts := rt.Info.Root, scanOptions(rt.Info)
		var builder build.Builder // nil: the runner's built-in coding agent
		if rt.Info.Builder == project.BuilderClaudeCode {
			builder = &claudecode.Builder{} // held to the same rules through its hooks
		}
		return build.Project{ID: id, Root: root, Engine: rt.Engine, Objects: rt.Store, Builder: builder,
			Scan: func() (drift.Code, error) { return gocode.Scan(root, opts) },
			// The project's rules for the builder's hands.
			Hands: hands.Settings{Level: rt.Info.HandLevel, Allowed: rt.Info.AllowedCommands, Root: root, Home: *home},
			Remember: func(command string) error {
				_, err := reg.Update(id, func(p *project.Info) error {
					p.AllowedCommands = append(p.AllowedCommands, command)
					return nil
				})
				return err
			},
		}, nil
	}
	runner := &build.Runner{
		Builder: &agent.Builder{LLM: gateway}, // the built-in coding agent, on the model set for "build"
		Tokens:  server,
		MCPURL:  func(id string) string { return "http://" + *addr + "/v1/projects/" + id + "/mcp" },
		// The user's test command for the project, or the detected one.
		TestCommand: func(root string) []string {
			if p, ok := reg.FindByRoot(root); ok {
				return p.Tests(build.DefaultTestCommand)
			}
			return build.DefaultTestCommand(root)
		},
	}
	flowapi.Mount(server, flowapi.Deps{
		Project: buildProject,
		Files: func(ctx context.Context, id string) ([]string, error) {
			p, err := buildProject(ctx, id)
			if err != nil {
				return nil, err
			}
			code, err := p.Scan()
			return code.Files, err
		},
		Planner: gateway,
		// Construction waits for the project's working document (spec 7).
		RequireProjectDoc: true,
		Runner:            runner,
		Safety:            policy.SafetyNet{BlockRollback: true}, // spec 8: a block can be rolled back on its own
		Background:        ctx,
	})
	mountVersions(server, *home, func(id string) bool { _, busy := runner.Active(id); return busy }, reg)
	projectapi.Mount(server, projectapi.Deps{Registry: reg, Active: func(id string) bool { _, busy := runner.Active(id); return busy }})
	mcpserver.Mount(server, mcpserver.Deps{Project: buildProject, Active: runner.Active})
	srv := &http.Server{Addr: *addr, Handler: api.WithCORS(server.Handler(), api.DefaultOrigins), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("tealprint-core on http://%s (home %s, %d projects)", *addr, *home, len(reg.List()))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	parentGone := make(chan struct{})
	if *parentPID > 0 {
		go watchParent(*parentPID, parentGone)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-stop:
		log.Printf("shutting down")
	case <-parentGone:
		log.Printf("desktop app exited, shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// registerSelf adds TealPrint's own source folder as a self-hosted project,
// reusing the data folder of the single-project layout when it exists.
func registerSelf(reg *project.Registry, home, repo string) error {
	if _, ok := reg.FindByRoot(repo); ok {
		return nil
	}
	dataDir := ""
	if legacy := filepath.Join(home, "projects", "tealprint"); dirExists(legacy) {
		dataDir = legacy
	}
	_, err := reg.Add("TealPrint", repo, dataDir, true)
	return err
}

// projects adapts the project manager to what the API needs.
type projects struct{ m *project.Manager }

func info(p project.Info) api.ProjectInfo {
	return api.ProjectInfo{ID: p.ID, Name: p.Name, Root: p.Root, SelfHost: p.SelfHost}
}

func (p projects) List() []api.ProjectInfo {
	var out []api.ProjectInfo
	for _, i := range p.m.Registry().List() {
		if i.Hidden {
			continue
		}
		out = append(out, info(i))
	}
	return out
}

func (p projects) Create(ctx context.Context, name, root string) (api.ProjectInfo, error) {
	created, err := p.m.Registry().Add(name, root, "", false)
	if err != nil {
		return api.ProjectInfo{}, err
	}
	if _, err := p.m.Runtime(ctx, created.ID); err != nil {
		return api.ProjectInfo{}, err
	}
	return info(created), nil
}

func (p projects) Runtime(ctx context.Context, id string) (api.Runtime, error) {
	rt, err := p.m.Runtime(ctx, id)
	if err != nil {
		return api.Runtime{}, err
	}
	opts := scanOptions(rt.Info)
	root := rt.Info.Root
	return api.Runtime{
		Engine: rt.Engine,
		Types:  rt.Types,
		Drift: func(ctx context.Context) (any, error) {
			code, err := gocode.Scan(root, opts)
			if err != nil {
				return nil, err
			}
			var report drift.Report
			rt.Projection.Read(func(g *graph.Graph, _ int64) { report = drift.Check(g, code) })
			// Marked changes that are no longer in the code (spec 9).
			fs, err := build.MarkFindings(ctx, rt.Engine.Log(), rt.Store, root)
			if err != nil {
				return nil, err
			}
			report.Add(fs...)
			return report, nil
		},
	}, nil
}

// scanOptions picks how a project's code is scanned for drift checks.
func scanOptions(p project.Info) gocode.Options {
	if p.SelfHost {
		return seed.ScanOptions()
	}
	opts := gocode.GenericOptions()
	opts.SkipDirs = append(opts.SkipDirs, p.Ignore...)
	opts.SkipDirs = append(opts.SkipDirs, build.GitignoreDirs(p.Root)...)
	return opts
}

// watchParent closes gone when the parent process exits, so a crashed or
// force-killed desktop app does not leave the core running.
func watchParent(pid int, gone chan<- struct{}) {
	defer close(gone)
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	p.Wait()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func defaultHome() string { return versions.DefaultHome() }
