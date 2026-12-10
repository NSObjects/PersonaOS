package promptcompiler

import "strings"

// IdleFollowUpNoop is an internal exact response marker, not spoken text.
const IdleFollowUpNoop = "[[NO_FOLLOW_UP]]"

const idleEventInput = "【服务端事件：idle_follow_up】已完成一次正常交流且空闲达到阈值；这不是用户消息。"

const idleInstruction = "\n本轮是已授权的主动交流事件，不是用户发言。仅根据真实近期对话和角色人格，判断是否值得自然跟进；有合适话题时只说一句简短的话（最多200字符），没有合适话题则仅输出 " + IdleFollowUpNoop + "。不要假装用户刚说了什么，不要猜测用户当前在做什么或是否在场，不使用工具、设备动作或外部信息，不要求用户必须回复，不输出内部过程。"

func currentInput(in CompileInput) string {
	if in.IdleFollowUp {
		return idleEventInput
	}
	return strings.TrimSpace(in.CurrentMessage)
}

func (r *CompileResult) appendIdleInstruction(enabled bool) {
	if enabled {
		r.appendInstruction(instructionBlock{"idle_follow_up_policy", idleInstruction})
	}
}
