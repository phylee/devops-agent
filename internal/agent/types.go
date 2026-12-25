package agent

import (
	ciapi "devops-agent/internal/ci"
	"devops-agent/internal/deploy"
	mcpclient "devops-agent/internal/mcp"
	llm "devops-agent/internal/model"
	"devops-agent/internal/observe"
	pipelines "devops-agent/internal/pipeline"
	skills "devops-agent/internal/skill"
	"devops-agent/internal/workspace"
)

// Keep Wails signatures stable while the domain packages own the data types.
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
type Artifact = ciapi.Artifact
type BuildLog = ciapi.BuildLog
type BuildSource = ciapi.BuildSource
type CIConfig = ciapi.CIConfig
type CIDraft = ciapi.CIDraft
type CIReport = ciapi.CIReport
type JenkinsQueueItem = ciapi.JenkinsQueueItem
type Run = ciapi.Run
type KubeInfo = deploy.KubeInfo
type PodStatus = deploy.PodStatus
type ResourceApply = deploy.ResourceApply
type WorkloadStatus = deploy.WorkloadStatus
type ChangeEvent = observe.ChangeEvent
type Check = observe.Check
type Connection = observe.Connection
type ElasticOptions = observe.ElasticOptions
type Environment = observe.Environment
type EnvironmentObservation = observe.EnvironmentObservation
type Evidence = observe.Evidence
type Finding = observe.Finding
type GrafanaDatasource = observe.GrafanaDatasource
type GrafanaOptions = observe.GrafanaOptions
type Incident = observe.Incident
type InvestigationScope = observe.InvestigationScope
type LogLine = observe.LogLine
type LogResult = observe.LogResult
type LogSignature = observe.LogSignature
type ObservabilityInput = observe.ObservabilityInput
type ObservabilityView = observe.ObservabilityView
type Observation = observe.Observation
type ObservationDiscovery = observe.ObservationDiscovery
type ObservationSource = observe.ObservationSource
type ObservedEnvironment = observe.ObservedEnvironment
type QuickRequest = observe.QuickRequest
type SourceChoice = observe.SourceChoice
type PipelineConfig = pipelines.PipelineConfig
type PipelineDefinition = pipelines.PipelineDefinition
