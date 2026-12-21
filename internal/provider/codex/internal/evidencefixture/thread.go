package evidencefixture

func ThreadStarted() string {
	return `{"type":"thread.started","thread_id":"` + ThreadID + `"}`
}
