package control

import "slices"

// Semantic spelling of the previously evaluated speech vocabulary. The list
// describes expression intent, not support by an arbitrary provider or voice.
// A runtime must select a verified subset before advertising any entry.
var speechVocabulary = [...]Capability{
	{Kind: Voice, Code: "natural", Description: "仅初始自然表达，不可用于重置"},
	{Kind: Voice, Code: "angry", Description: "愤怒"},
	{Kind: Voice, Code: "crying", Description: "哭着说"},
	{Kind: Voice, Code: "desperate", Description: "急切"},
	{Kind: Voice, Code: "disgusted", Description: "厌恶"},
	{Kind: Voice, Code: "excited", Description: "兴奋"},
	{Kind: Voice, Code: "fearful", Description: "害怕"},
	{Kind: Voice, Code: "frustrated", Description: "懊恼"},
	{Kind: Voice, Code: "happy", Description: "愉快"},
	{Kind: Voice, Code: "muttering", Description: "嘟囔"},
	{Kind: Voice, Code: "nervous", Description: "紧张"},
	{Kind: Voice, Code: "panicked", Description: "惊慌"},
	{Kind: Voice, Code: "sad", Description: "伤心"},
	{Kind: Voice, Code: "sarcastic", Description: "讽刺"},
	{Kind: Voice, Code: "shouting", Description: "大喊"},
	{Kind: Voice, Code: "stammering", Description: "结巴"},
	{Kind: Voice, Code: "surprised", Description: "惊讶"},
	{Kind: Voice, Code: "tired", Description: "疲惫"},
	{Kind: Voice, Code: "trembling", Description: "声音发抖"},
	{Kind: Voice, Code: "whispering", Description: "耳语"},
	{Kind: Sound, Code: "chuckles", Description: "轻笑"},
	{Kind: Sound, Code: "clears_throat", Description: "清嗓"},
	{Kind: Sound, Code: "coughs", Description: "咳嗽"},
	{Kind: Sound, Code: "exhales_sharply", Description: "急呼气"},
	{Kind: Sound, Code: "gasps", Description: "倒吸气"},
	{Kind: Sound, Code: "giggles", Description: "咯咯笑"},
	{Kind: Sound, Code: "groans", Description: "痛哼"},
	{Kind: Sound, Code: "inhales_deeply", Description: "深吸气"},
	{Kind: Sound, Code: "laughs", Description: "笑声"},
	{Kind: Sound, Code: "pants", Description: "急喘"},
	{Kind: Sound, Code: "scoffs", Description: "嗤笑"},
	{Kind: Sound, Code: "sighs", Description: "叹气"},
	{Kind: Sound, Code: "sneezes", Description: "喷嚏"},
	{Kind: Sound, Code: "sniffs", Description: "吸鼻子"},
	{Kind: Sound, Code: "sobs", Description: "抽泣"},
	{Kind: Sound, Code: "wheezing", Description: "喘鸣"},
	{Kind: Sound, Code: "yawns", Description: "哈欠"},
}

// SpeechVocabulary returns the semantic catalog, not a provider capability
// claim. Callers choose a supported subset when creating a turn snapshot.
func SpeechVocabulary() []Capability {
	return slices.Clone(speechVocabulary[:])
}
