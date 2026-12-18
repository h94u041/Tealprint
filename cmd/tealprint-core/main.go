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
	"slices"
	"sync"
	"time"

	"github.com/h94u041/tig"
	agentcc "tealprint/capabilities/agent/claudecode"
	agentgemini "tealprint/capabilities/agent/geminicli"
	"tealprint/capabilities/builder/agent"
	"tealprint/capabilities/builder/claudecode"
	"tealprint/capabilities/llm/anthropic"
	claudecodellm "tealprint/capabilities/llm/claudecode"
	"tealprint/capabilities/llm/codexcli"
	"tealprint/capabilities/llm/geminicli"
	"tealprint/capabilities/llm/openaicompat"
	"tealprint/capabilities/resolver/gocode"
	"tealprint/capabilities/search/fts"
	"tealprint/capabilities/secret/dpapi"
	"tealprint/capabilities/store/sqlite"
	"tealprint/capabilities/tray/win32"
	"tealprint/internal/agentapi"
	"tealprint/internal/agentcmd"
	"tealprint/internal/aiconfig"
	"tealprint/internal/api"
	"tealprint/internal/blocks"
	"tealprint/internal/build"
	"tealprint/internal/convo"
	"tealprint/internal/docs"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/mcpserver"
	"tealprint/internal/mcpsrc"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
	"tealprint/internal/project"
	"tealprint/internal/projectapi"
	"tealprint/internal/resident"
	"tealprint/internal/search"
	"tealprint/internal/store"
	"tealprint/internal/verify"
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
	parentPID := flag.Int("parent-pid", 0, "end with this process, after a running construction (set by the desktop app)")
	desktopExe := flag.String("desktop", "", "the desktop app, to open again from the tray (set by the desktop app)")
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
			return nil
		})
	defer manager.Close()

	ctx := context.Background()
	for _, p := range reg.List() {
		if _, err := manager.Runtime(ctx, p.ID); err != nil {
			return err // refuse to start on a broken project rather than serve wrong state
		}
	}

	gateway, err := llm.NewGateway(filepath.Join(*home, "llm.json"), dpapi.New(filepath.Join(*home, "secrets")), anthropic.New(), openaicompat.New(), claudecodellm.New(), geminicli.New(), codexcli.New())
	if err != nil {
		return err
	}

	server := api.New(projects{manager}, userToken)
	aiconfig.Mount(server, gateway)

	var opened sync.Map   // projects opened in this run
	var flow flowapi.Deps // set below; taking over an empty project needs it
	buildProject := func(ctx context.Context, id string) (build.Project, error) {
		rt, err := manager.Runtime(ctx, id)
		if err != nil {
			return build.Project{}, err
		}
		root, opts := rt.Info.Root, scanOptions(rt.Info)
		var builder build.Builder // nil: the runner's built-in coding agent
		if rt.Info.Builder == project.BuilderClaudeCode {
			// Held to the same rules through its hooks, with the model chosen for construction.
			builder = &claudecode.Builder{Model: func() string { return gateway.ClaudeCodeModel(llm.TaskBuild) }}
		}
		p := build.Project{ID: id, Root: root, Engine: rt.Engine, Objects: rt.Store, Builder: builder,
			// Snapshots: the folders that are not the project's own files, and
			// where the cache of unchanged files is kept.
			Skip: snapshotSkip(opts), Cache: rt.Info.DataDir,
			// The project's rules for the builder's hands.
			Hands: hands.Settings{Level: rt.Info.HandLevel, Mode: rt.Info.PermissionMode, Allowed: rt.Info.AllowedCommands, Root: root, Home: *home},
			// The permission mode as it is now: it can change during construction.
			Mode: func() string {
				info, _ := reg.Get(id)
				return info.PermissionMode
			},
			// How many build at once, as it is now (並行施工).
			Parallel: func() int {
				info, _ := reg.Get(id)
				return info.Parallel
			},
			Sources: mcpsrc.On(rt.Info.MCPSources),
			// 暢通 (W1): the AI decides in the user's place.
			Decide: smoothDecider(rt.Info.Smooth, gateway),
			AutoPort: func() bool {
				info, _ := reg.Get(id)
				return info.AutoPort
			},
			SetAutoPort: func(on bool) error {
				_, err := reg.Update(id, func(p *project.Info) error {
					p.AutoPort = on
					return nil
				})
				return err
			},
			Remember: func(command string) error {
				_, err := reg.Update(id, func(p *project.Info) error {
					p.AllowedCommands = append(p.AllowedCommands, command)
					return nil
				})
				return err
			},
		}
		// Opening a project is a key moment for tig: once per run, in the background.
		if _, seen := opened.LoadOrStore(id, true); !seen {
			// Managing a folder: its .tealprint folder, kept when it is there.
			if err := os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755); err != nil {
				log.Printf(".tealprint of %s: %v", id, err)
			}
			// A project has its .tig from the moment it is opened (spec 32).
			if err := build.OpenTig(ctx, p, events.ActorTealPrint); err != nil {
				log.Printf("tig of %s: %v", id, err)
			}
			// The project document was renamed to .tealprint/tealprint.md.
			if moved, err := docs.MigrateProjectDoc(ctx, p.Engine, root); err != nil {
				log.Printf("project document of %s: %v", id, err)
			} else if len(moved) > 0 {
				build.AdvanceBaseline(ctx, p, moved, "專案總文檔改名成 tealprint.md")
			}
			// A project with no main document gets one: its title, until 開始問答 writes it.
			if _, err := docs.Seed(ctx, p.Engine, root, rt.Info.Name); err != nil {
				log.Printf("main document of %s: %v", id, err)
			}
			// Lines edited while it was closed, and old bold marks, come up to date.
			if _, err := build.SyncLines(ctx, p, events.ActorTealPrint, "同步文檔的行標記"); err != nil {
				log.Printf("sync lines of %s: %v", id, err)
			}
			// Planning left by the last run (TealPrint closed while planning) is interrupted.
			flowapi.RecoverPlanning(ctx, p)
			go func() {
				ctx0 := context.Background()
				if _, err := build.Snap(ctx0, p, tig.ReasonOpen, events.ActorTealPrint); err != nil {
					log.Printf("tig: snapshot on open %s: %v", id, err)
				}
			}()
		}
		return p, nil
	}
	// A project's conversations (kept by Claude Code when a subscription is used).
	keeper := func(p build.Project) convo.Keeper {
		name := p.ID
		if info, ok := reg.Get(p.ID); ok {
			name = info.Name
		}
		return convo.Keeper{Engine: p.Engine, Root: p.Root, Project: name, Picture: func(ctx context.Context) blocks.Picture {
			pic, _ := build.PictureOf(ctx, p)
			return pic
		}}
	}
	runner := &build.Runner{
		Converse: func(p build.Project, object string, inner llm.Completer) llm.Completer {
			return keeper(p).For(object, inner)
		},
		Builder: &agent.Builder{LLM: gateway}, // the built-in coding agent, on the model set for "build"
		Terms:   gateway,                      // term drift, on the model set for "terms"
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
	retrieval := &search.Pool{Open: fts.Open}
	verifier := verify.NewManager()
	defer retrieval.Close()
	flow = flowapi.Deps{
		Project: buildProject,
		Files: func(ctx context.Context, id string) ([]string, error) {
			info, ok := reg.Get(id)
			if !ok {
				return nil, fmt.Errorf("找不到專案 %s", id)
			}
			code, err := gocode.Scan(info.Root, scanOptions(info))
			return code.Files, err
		},
		Planner: gateway,
		Talk:    func(p build.Project) plan.Completer { return keeper(p).Wrap(gateway) },
		// Construction waits for the project's working document (spec 7).
		RequireProjectDoc: true,
		Runner:            runner,
		Safety:            policy.SafetyNet{BlockRollback: true}, // spec 8: a block can be rolled back on its own
		Background:        ctx,
		// Retrieval: one full-text index per project, in its data folder.
		Search: retrieval,
		// Verifications you run (spec 28) stop when the core ends.
		Verify: verifier,
		// Troubleshooting looks at what calling an AI needs (spec 5.14).
		AI: aiconfig.Diagnose(gateway),
	}
	defer verifier.StopAll()
	flowapi.Mount(server, flow)
	mountVersions(server, *home, func(id string) bool { _, busy := runner.Active(id); return busy }, reg)
	projectapi.Mount(server, projectapi.Deps{Registry: reg, Active: func(id string) bool { _, busy := runner.Active(id); return busy }})
	mcpserver.Mount(server, mcpserver.Deps{Project: buildProject, Active: runner.ActiveFor})
	// The agent's commands and Remote Control, on the project's conversation (R1–R4).
	remotes := agentcmd.NewRemotes()
	defer remotes.StopAll()
	agentapi.Mount(server, agentapi.Deps{
		Project: buildProject,
		Keeper:  keeper,
		Agents:  []agentcmd.Agent{agentcc.New(), agentgemini.New()},
		Remotes: remotes,
		Direct: func(id string) []string {
			info, _ := reg.Get(id)
			return info.DirectAgentCommands
		},
		Allow: func(id, command string) error {
			_, err := reg.Update(id, func(p *project.Info) error {
				if !slices.Contains(p.DirectAgentCommands, command) {
					p.DirectAgentCommands = append(p.DirectAgentCommands, command)
				}
				return nil
			})
			return err
		},
	})

	// When the core ends: with the desktop app, after a running construction,
	// or never while resident (spec 3.1).
	desktop := *desktopExe
	if desktop == "" {
		desktop = besideCore("tealprint-desktop.exe")
	}
	stay := &resident.Keeper{Home: *home, Busy: runner.Busy, Desktop: desktop, Token: userToken,
		Tray: &win32.Tray{IconFrom: desktop}}
	runner.Finished = func(p build.Project, csID, goal, status string, stopped bool) {
		title := "TealPrint"
		if info, ok := reg.Get(p.ID); ok {
			title += " · " + info.Name
		}
		switch {
		case stopped:
			stay.Notify(title, "施工已停下："+goal)
		case status == policy.StatusBuilt:
			stay.Notify(title, "施工完成，等你確認："+goal)
		default:
			stay.Notify(title, "施工沒有成功："+goal)
		}
	}
	resident.Mount(server, stay)
	srv := &http.Server{Addr: *addr, Handler: api.WithCORS(server.Handler(), api.DefaultOrigins), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("tealprint-core on http://%s (home %s, %d projects)", *addr, *home, len(reg.List()))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	if *parentPID > 0 {
		stay.WatchPID(*parentPID)
	}
	done, ended := make(chan struct{}), make(chan struct{})
	defer close(done)
	go func() { stay.Run(done, time.Second); close(ended) }()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-stop:
		log.Printf("shutting down")
	case <-ended:
		log.Printf("desktop app closed and no construction running, shutting down")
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
	return api.Runtime{
		Engine: rt.Engine,
		Types:  rt.Types,
	}, nil
}

// scanOptions picks how a project's code is scanned.
func scanOptions(p project.Info) gocode.Options {
	opts := gocode.GenericOptions()
	opts.SkipDirs = append(opts.SkipDirs, p.Ignore...)
	opts.SkipDirs = append(opts.SkipDirs, build.GitignoreDirs(p.Root)...)
	return opts
}

// snapshotSkip are the folders a snapshot of a project without Git leaves
// out: what the scan skips, except test data (it is the project's own).
func snapshotSkip(opts gocode.Options) []string {
	var out []string
	for _, d := range append(append([]string{}, gocode.DefaultSkipDirs...), opts.SkipDirs...) {
		if d != "testdata" {
			out = append(out, d)
		}
	}
	return out
}

// besideCore returns a file next to the core's executable, or "".
func besideCore(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), name)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func defaultHome() string { return versions.DefaultHome() }

// smoothDecider is the AI deciding in the user's place when the project is 暢通 (W1); nil asks the user.
func smoothDecider(on bool, c llm.Completer) build.Decider {
	if !on {
		return nil
	}
	return build.AIDecider(c)
}
