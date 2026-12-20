package packs

import "slices"

// CoreActionKinds are the action kinds that core runs. A pack may not
// declare an action of one of these kinds.
var CoreActionKinds = []string{
	"send_webhook", "graphjin.api_mutation", "code_create_issue", "code_draft_patch", "group_admin",
	"user_admin", "channel_admin", "data_source_admin", "source_config_admin", "eval_send_notice",
}

func IsCoreActionKind(kind string) bool { return slices.Contains(CoreActionKinds, kind) }
