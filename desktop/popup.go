package main

import (
	"errors"
	"net/url"
	"os/exec"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// What a verification shows (spec 29) pops out of TealPrint: a web page in a
// new window of your default browser, a run's output in a window of its own.

// OpenWindow opens a web address (or a file of the project) in a new window
// of your default browser; when there is no way to ask it for a new window,
// it opens the usual way.
func (c *Core) OpenWindow(target string) error {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file") {
		return errors.New("只能打開網址或專案裡的檔案")
	}
	if exe, args := newWindow(u.Scheme, target); exe != "" {
		if err := exec.Command(exe, args...).Start(); err == nil {
			return nil
		}
	}
	return application.Get().Browser.OpenURL(target)
}

// OpenOutput shows a verification's output in a window of its own, one per
// verification: asking again brings it to the front.
func (c *Core) OpenOutput(project, id, title string) {
	app := application.Get()
	name := "output:" + id
	if w, ok := app.Window.GetByName(name); ok {
		if w.IsMinimised() {
			w.Restore()
		}
		w.Show()
		w.Focus()
		return
	}
	q := url.Values{"popup": {"output"}, "project": {project}, "id": {id}, "title": {title}}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             name,
		Title:            "驗證：" + title,
		Width:            920,
		Height:           620,
		BackgroundColour: application.NewRGB(6, 9, 15),
		URL:              "/?" + q.Encode(),
	})
}
