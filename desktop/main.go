// Command tealprint-desktop is the TealPrint desktop client (Wails v3). It is
// only a client: it starts the core service if needed and talks to it through
// the same /v1 API as every other client (spec 3.1).
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	core, err := StartCore()
	if err != nil {
		log.Fatal(err)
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
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
