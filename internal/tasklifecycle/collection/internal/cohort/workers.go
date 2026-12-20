package cohort

// Run runs work once per index on its own goroutine. Every worker
// announces readiness and waits; the caller releases all of them together once
// the last is ready, so no worker's work starts before every worker exists.
// It returns each worker's error by index after all workers have finished.
func Run(workers int, work func(index int) error) []error {
	errs := make([]error, workers)
	ready := make(chan struct{}, workers)
	start := make(chan struct{})
	finished := make(chan struct{}, workers)
	for index := range workers {
		go func() {
			ready <- struct{}{}
			<-start
			errs[index] = work(index)
			finished <- struct{}{}
		}()
	}
	for range workers {
		<-ready
	}
	close(start)
	for range workers {
		<-finished
	}
	return errs
}
