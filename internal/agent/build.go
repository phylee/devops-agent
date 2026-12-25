package agent

// TriggerBuild delegates execution to the saved CI platform; scripts stay there.
func (e *Engine) TriggerBuild(project, ref string, inputs map[string]string) (string, error) {
	p, err := e.Platform(project)
	if err != nil {
		return "", err
	}
	return p.ciClient().TriggerBuild(ref, inputs)
}

func (e *Engine) BuildRuns(project string) ([]Run, error) {
	p, err := e.Platform(project)
	if err != nil {
		return nil, err
	}
	return p.ciClient().BuildRuns()
}
