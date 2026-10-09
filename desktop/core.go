package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"tealprint/internal/versions"
)

const defaultCoreAddr = "127.0.0.1:7477"

// Connection is what the frontend needs to reach the core. The token lives only
// in memory: it is passed to the core through its environment, never written to disk.
type Connection struct {
	BaseURL      string `json:"baseURL"`
	Token        string `json:"token"`
	StartedByApp bool   `json:"startedByApp"`
}

// Core launches and owns the core process. Its exported methods are bound to the frontend.
type Core struct {
	conn Connection
	cmd  *exec.Cmd
}

// StartCore starts tealprint-core next to this executable, unless one is already
// listening. An already running core belongs to someone else, so its token must
// be given through TEALPRINT_USER_TOKEN.
func StartCore() (*Core, error) {
	addr := envOr("TEALPRINT_CORE_ADDR", defaultCoreAddr)
	c := &Core{conn: Connection{BaseURL: "http://" + addr}}

	// Started by another version that is quitting: let its core stop first.
	if os.Getenv("TEALPRINT_HANDOFF") != "" {
		for deadline := time.Now().Add(15 * time.Second); healthy(c.conn.BaseURL) && time.Now().Before(deadline); {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if healthy(c.conn.BaseURL) {
		c.conn.Token = os.Getenv("TEALPRINT_USER_TOKEN")
		if c.conn.Token == "" {
			return nil, errors.New("a core is already running on " + addr + "; set TEALPRINT_USER_TOKEN to connect to it")
		}
		return c, nil
	}

	bin, err := coreBinary()
	if err != nil {
		return nil, err
	}
	c.conn.Token = newToken()
	c.conn.StartedByApp = true
	args := []string{"-addr", addr, "-parent-pid", strconv.Itoa(os.Getpid())}
	root := repoRoot(bin)
	if root == "" {
		// A version built by TealPrint lives outside the source folder.
		if st, err := versions.Load(versions.DefaultHome()); err == nil {
			root = st.Repo
		}
	}
	if root != "" {
		args = append(args, "-repo", root) // self-hosting: TealPrint manages its own source as a project
	}
	c.cmd = exec.Command(bin, args...)
	c.cmd.Env = append(os.Environ(), "TEALPRINT_USER_TOKEN="+c.conn.Token)
	c.cmd.Stdout, c.cmd.Stderr = os.Stdout, os.Stderr
	hideWindow(c.cmd)
	if err := c.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start core: %w", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for !healthy(c.conn.BaseURL) {
		if time.Now().After(deadline) {
			c.stop()
			return nil, errors.New("core did not become healthy within 10s")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return c, nil
}

// Connection returns the core address and the user token for the frontend's API client.
func (c *Core) Connection() Connection { return c.conn }

// Version is this build's version ("dev" when built by hand).
func (c *Core) Version() string { return version }

// Restart starts the version the user chose (or the installed app) and quits
// this one. The new app waits for this core to stop.
func (c *Core) Restart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := handOver(versions.Target(versions.DefaultHome(), exe)); err != nil {
		return err
	}
	application.Get().Quit()
	return nil
}

// PickFolder lets the user choose a project's source folder. It returns "" when cancelled.
func (c *Core) PickFolder() (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("選擇專案的原始碼資料夾").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
}

// stop ends the core if this app started it. Default runtime mode: the core
// ends with the app (spec 3.1); resident mode comes in M5.
func (c *Core) stop() {
	if c.cmd == nil || c.cmd.Process == nil {
		return
	}
	if err := c.cmd.Process.Kill(); err != nil {
		log.Printf("stop core: %v", err)
	}
	c.cmd.Wait()
	c.cmd = nil
}

func coreBinary() (string, error) {
	if p := os.Getenv("TEALPRINT_CORE_BIN"); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	for _, p := range []string{
		filepath.Join(filepath.Dir(exe), "tealprint-core.exe"),
		filepath.Join(filepath.Dir(exe), "..", "..", "bin", "tealprint-core.exe"), // dev layout: desktop/bin -> repo bin
	} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("tealprint-core.exe not found next to the desktop app (set TEALPRINT_CORE_BIN)")
}

// repoRoot finds the TealPrint source folder above the core binary, if any.
func repoRoot(bin string) string {
	if r := os.Getenv("TEALPRINT_REPO"); r != "" {
		return r
	}
	dir, _ := filepath.Abs(filepath.Dir(bin))
	for i := 0; i < 4 && dir != filepath.Dir(dir); i++ {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && strings.HasPrefix(strings.TrimSpace(string(data)), "module tealprint") {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

func healthy(baseURL string) bool {
	client := http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get(baseURL + "/v1/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func newToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
