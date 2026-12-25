package agent

// Only use identifiers to construct requests on the saved Jenkins server.
// Queue and executable URLs supplied by the remote server are never fetched.
func (e *Engine) JenkinsQueue(project string, queueID int64, branch string, number int64) (JenkinsQueueItem, error) {
	var item JenkinsQueueItem
	p, err := e.Platform(project)
	if err != nil {
		return item, err
	}
	return p.ciClient().JenkinsQueue(queueID, branch, number)
}
