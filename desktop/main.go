// Command tealprint-desktop is the TealPrint desktop client (Wails v3). It is
// only a client: it starts the core service if needed and talks to it through
// the same /v1 API as every other client (spec 3.1).
package main

import (
	"embed"
	"errors"
	"log"
	"os"
	"os/exec"

	"github.com/wailsapp/wails/v3/pkg/application"

	"tealprint/internal/versions"
)

// version is set at build time (-X main.version=...) for TealPrint's own builds.
var version = "dev"

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// The stable app hands over to the version the user chose (spec 14).
	home := versions.DefaultHome()
	if exe, err := os.Executable(); err == nil {
		if target, err := versions.Launch(home, exe); err == nil && target != "" {
			if err := handOver(target); err == nil {
				return
			}
			log.Printf("hand over to %s failed; running this version", target)
		}
	}

	core, err := StartCore()
	if errors.Is(err, ErrOpenedByCore) {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	if exe, err := os.Executable(); err == nil {
		versions.Healthy(home, exe) // this version came up
	}

	app := application.New(application.Options{
		Name:        "TealPrint",
		Description: "Self-hosting AI engineering harness",
		Services: []application.Service{
			application.NewService(core),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		OnShutdown: core.stop,
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "TealPrint",
		Width:            1280,
		Height:           800,
		BackgroundColour: application.NewRGB(6, 9, 15),
		URL:              "/",
		// F9 records what you say only while it is held (U2); nothing else is allowed.
		Permissions: map[application.PermissionType]application.Permission{application.PermissionMicrophone: application.PermissionAllow},
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// handOver starts another build of the desktop app; it waits for this one's
// core to go away before starting its own.
func handOver(exe string) error {
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "TEALPRINT_HANDOFF=1")
	return cmd.Start()
}
