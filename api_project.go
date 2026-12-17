package main

import (
	"devops-agent/internal/agent"
	"devops-agent/internal/workspace"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) PickDirectory(title string) (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}
func (a *App) PickFile(title string) (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}
func (a *App) Project(path string) (agent.Project, error) { return workspace.Inspect(path) }
