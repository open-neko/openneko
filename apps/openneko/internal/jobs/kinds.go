package jobs

import "github.com/riverqueue/river"

// Kinds lists the kind of each job that OpenNeko runs.
func Kinds() []string {
	args := []river.JobArgs{
		ActionExecuteArgs{}, BootstrapMetricsBuildArgs{}, BotNameSweepArgs{}, BotWakeArgs{}, BusinessProfileBuildArgs{},
		ChannelDeliverArgs{}, CronSweepArgs{}, DirectorySyncArgs{}, EmbeddingIndexArgs{}, EmbeddingSweepArgs{},
		IndustryInsightsBuildArgs{}, MetricRefreshArgs{}, MetricSweepArgs{}, OutputSweepArgs{}, SkillLearnArgs{},
		SSOSetupPollArgs{}, WebPushArgs{}, WorkflowAPISweepArgs{}, WorkflowRunFireArgs{}, WorkRunArgs{},
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = a.Kind()
	}
	return out
}
