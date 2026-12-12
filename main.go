package main

import (
	"context"
	"devops-agent/internal/agent"
	"fmt"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type App struct {
	core *agent.Engine
	ctx  context.Context
}

func (a *App) PickDirectory(title string) (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}
func (a *App) PickFile(title string) (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}
func (a *App) Project(path string) (agent.Project, error)           { return agent.Inspect(path) }
func (a *App) Settings() (agent.Settings, error)                    { return a.core.Settings() }
func (a *App) SaveBudget(maxSteps int) error                        { return a.core.SaveBudget(maxSteps) }
func (a *App) Create(r agent.Request) (string, error)               { return a.core.Create(r) }
func (a *App) Tasks(p string) ([]agent.Task, error)                 { return a.core.Tasks(p) }
func (a *App) Task(k string) (agent.Task, error)                    { return a.core.Task(k) }
func (a *App) Send(k, text string) error                            { return a.core.Send(k, text) }
func (a *App) Events(id string, after int64) ([]agent.Event, error) { return a.core.Events(id, after) }
func (a *App) Resume(id string) error                               { return a.core.Resume(id) }
func (a *App) Cancel(id string)                                     { a.core.Cancel(id) }
func (a *App) Skills() ([]agent.Skill, error)                       { return a.core.Skills() }
func (a *App) PreviewSkill(dir string) (agent.Skill, error)         { return agent.PreviewSkill(dir) }
func (a *App) SaveSkill(s agent.Skill) (agent.Skill, error)         { return a.core.SaveSkill(s) }
func (a *App) Bindings(p string) ([]agent.Binding, error)           { return a.core.Bindings(p) }
func (a *App) BindSkill(p, name, version string, on bool) error {
	return a.core.BindSkill(p, name, version, on)
}
func (a *App) UninstallSkill(name string) error                { return a.core.UninstallSkill(name) }
func (a *App) Servers() ([]agent.ServerView, error)            { return a.core.Servers() }
func (a *App) SaveServer(s agent.Server) (agent.Server, error) { return a.core.SaveServer(s) }
func (a *App) RemoveServer(id string) error                    { return a.core.RemoveServer(id) }
func (a *App) Connect(id string) error                         { return a.core.Connect(id) }
func (a *App) Disconnect(id string)                            { a.core.Disconnect(id) }
func (a *App) Allow(p, s, t string, on bool) error             { return a.core.Allow(p, s, t, on) }
func (a *App) Grants(p string) ([]agent.Grant, error)          { return a.core.Grants(p) }
func (a *App) CallTool(task, server, name string, args map[string]any) (string, error) {
	ctx, c := context.WithTimeout(a.ctx, 30*time.Second)
	defer c()
	return a.core.CallTask(ctx, task, server, name, args)
}
func main() {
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

func (a *App) Platform(p string) (agent.Platform, error)          { return a.core.Platform(p) }
func (a *App) SuggestedPlatform(p string) (agent.Platform, error) { return agent.SuggestedPlatform(p) }
func (a *App) SavePlatform(p string, c agent.Platform) error      { return a.core.SavePlatform(p, c) }
func (a *App) Observability(p string) (agent.ObservabilityView, error) {
	return a.core.Observability(p)
}
func (a *App) SaveObservability(p string, in agent.ObservabilityInput) error {
	return a.core.SaveObservability(p, in)
}
func (a *App) TestConnection(p, id string) error { return a.core.TestConnection(p, id) }
func (a *App) TestConnectionConfig(c agent.Connection) error {
	return a.core.TestConnectionConfig(c)
}
func (a *App) Incidents(p string) ([]agent.Incident, error)      { return a.core.Incidents(p) }
func (a *App) IncidentByID(id string) (agent.Incident, error)    { return a.core.IncidentByID(id) }
func (a *App) InspectCI(p, run string) (agent.CIReport, error)   { return a.core.InspectCI(p, run) }
func (a *App) Investigate(p, env string) (agent.Incident, error) { return a.core.Investigate(p, env) }
func (a *App) PrepareRelease(p, env, kind, run, digest string) (agent.Release, error) {
	return a.core.PrepareRelease(p, env, kind, run, digest)
}
func (a *App) ApproveRelease(id string) error                    { return a.core.ApproveRelease(id) }
func (a *App) VerifyRelease(id string) (agent.Release, error)    { return a.core.VerifyRelease(id) }
func (a *App) Releases(p string) ([]agent.Release, error)        { return a.core.Releases(p) }
func (a *App) TestKube(p string) (agent.KubeInfo, error)         { return a.core.TestKube(p) }
func (a *App) TestKubeEnv(p, env string) (agent.KubeInfo, error) { return a.core.TestKubeEnv(p, env) }
func (a *App) TestKubeConfig(cfg, ctx string) (agent.KubeInfo, error) {
	return a.core.TestKubeConfig(cfg, ctx)
}
func (a *App) KubeContexts(path string) ([]string, error)  { return agent.KubeContexts(path) }
func (a *App) SuggestSkill(p, goal string) (string, error) { return a.core.SuggestSkill(p, goal) }

func (a *App) RetryCI(p, run, sha string) error { return a.core.RetryCI(p, run, sha) }

func (a *App) Models() ([]agent.Model, error) { return a.core.Models() }
func (a *App) SaveModel(m agent.Model, apiKey string, clear bool) (agent.Model, error) {
	return a.core.SaveModel(m, apiKey, clear)
}
func (a *App) ModelKey(id string) (string, error) { return a.core.ModelKey(id) }
func (a *App) ModelList(endpoint, modelID, apiKey string) ([]string, error) {
	return a.core.ModelList(endpoint, modelID, apiKey)
}
func (a *App) ActivateModel(id string) error { return a.core.ActivateModel(id) }
func (a *App) RemoveModel(id string) error   { return a.core.RemoveModel(id) }

func (a *App) TriggerBuild(p, ref string, inputs map[string]string) (string, error) {
	return a.core.TriggerBuild(p, ref, inputs)
}
func (a *App) BuildRuns(p string) ([]agent.Run, error)           { return a.core.BuildRuns(p) }
func (a *App) BuildLogs(p, run string) ([]agent.BuildLog, error) { return a.core.BuildLogs(p, run) }

func (a *App) TaskSummaries(p string, archived bool, offset int) (agent.TaskPage, error) {
	return a.core.TaskSummaries(p, archived, offset)
}
func (a *App) TaskView(p, id string) (agent.Task, error) { return a.core.TaskView(p, id) }
func (a *App) MessageSteps(p, id string, index int) ([]agent.Step, error) {
	return a.core.MessageSteps(p, id, index)
}
func (a *App) ArchiveTask(p, id string, archived bool) error {
	return a.core.ArchiveTask(p, id, archived)
}
func (a *App) DeleteTask(p, id string) error { return a.core.DeleteTask(p, id) }

func (a *App) Pipeline(p string) (agent.PipelineConfig, error)     { return a.core.Pipeline(p) }
func (a *App) SavePipeline(p string, c agent.PipelineConfig) error { return a.core.SavePipeline(p, c) }
func (a *App) TriggerPipeline(p, branch string) error              { return a.core.TriggerPipeline(p, branch) }
func (a *App) PipelineHistory(p string) ([]map[string]any, error)  { return a.core.PipelineHistory(p) }
