package tasks

type WorkflowRules struct {
	MinDays               int
	CorrectionRatePercent int
}

type GitRules struct {
	SurvivalDays    int
	SurvivalPercent int
	Fetch           bool
}
