package model

type Settings struct {
	HasAPIKey                        bool
	MaxSteps, Minutes, RetentionDays int
	ModelID, Endpoint, Model         string
}
