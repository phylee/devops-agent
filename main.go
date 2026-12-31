package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"devops-agent/internal/agent"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("DevOps Agent", (&App{}).ClientVersion())
		return
	}
	os.Setenv("PATH", strings.Join([]string{os.Getenv("PATH"), "/usr/local/bin", "/opt/homebrew/bin", "/usr/bin", "/bin"}, ":"))
	home, err := os.UserConfigDir()
	if err != nil {
		panic(err)
	}
	app := &App{}
	core, err := agent.Open(filepath.Join(home, "DevOps Agent"), func(k string) {
		if app.ctx != nil {
			runtime.EventsEmit(app.ctx, "task:changed", k)
		}
	})
	if err != nil {
		panic(err)
	}
	app.core = core
	defer core.Close()
	assets, err := assetServerOptions()
	if err != nil {
		panic(err)
	}
	err = wails.Run(&options.App{Title: "DevOps Agent", Width: 1210, Height: 820, MinWidth: 880, MinHeight: 640, AssetServer: assets, OnStartup: func(ctx context.Context) { app.ctx = ctx; enableNativeFullscreen(); devWatch(ctx) }, Bind: []interface{}{app}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}
