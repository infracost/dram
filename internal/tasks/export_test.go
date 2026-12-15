package tasks

func SetGitWorkers(n int) func() {
	previous := gitWorkers
	gitWorkers = n
	return func() { gitWorkers = previous }
}
