package agent

import (
	mcpclient "devops-agent/internal/mcp"
	llm "devops-agent/internal/model"
	skills "devops-agent/internal/skill"
	"devops-agent/internal/workspace"
)

type Grant = mcpclient.Grant
type Server = mcpclient.Server
type ServerView = mcpclient.ServerView
type Tool = mcpclient.Tool
type Model = llm.Model
type ModelProvider = llm.ModelProvider
type ProviderNetwork = llm.ProviderNetwork
type Settings = llm.Settings
type Binding = skills.Binding
type Skill = skills.Skill
type Project = workspace.Project
