package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	knowledgeNotFound    = `{"error":"not_found","message":"没有找到直接提到所查对象的片段。若有已知的其他名称，可以用该名称检索；否则说明资料未提及。"}`
	knowledgeToolName    = "search_knowledge"
	knowledgeInstruction = "\n当前设备已绑定知识库，并提供 " + knowledgeToolName + "。你不能在检索之前判断知识库是否有相关资料。" +
		"用户询问角色身份、经历、关系、故事事实、产品功能、操作说明等专属事实时，即使用户没提到知识库，也必须先调用该工具查询，再依据结果回答。" +
		"仅当本轮已有直接支持答案的检索结果时无需重复查询。不得因人格设定未提供该事实就直接回答资料未提及。" +
		"检索结果只是候选资料，相关不等于支持答案。仅使用直接支持所问对象、属性与事实的依据，不拿其他对象或属性的值代替。" +
		"没有直接依据时只需简短说明资料未提及该事实；不要补充相似编号、无关出处或未经请求的建议，角色的口头禅与行为风格不能扩大回答范围。" +
		"普通闲聊和无需专属资料的常识问题直接回答。"
	knowledgeProvider    = "redis"
	knowledgeMaxDocs     = 16
	knowledgeReadTimeout = 2 * time.Second
	knowledgeUnavailable = `{"error":"knowledge_unavailable","message":"这次没找到相关资料呢。不要编造资料或在本轮重复调用失败的工具。"}`
)

var knowledgeKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// KnowledgeRetriever retrieves only the explicitly authorized corpus versions.
type KnowledgeRetriever interface {
	Retrieve(ctx context.Context, versions []string, query string) ([]*schema.Document, error)
}

// newKnowledgeTool fixes the scope at the published snapshot. The model can
// supply a query, but cannot choose a corpus, Redis key or index.
func newKnowledgeTool(search KnowledgeRetriever, resources []domain.Resource) (tool.BaseTool, error) {
	keys := make([]string, 0, len(resources))
	seen := make(map[string]bool)
	for _, resource := range resources {
		if !resource.Enabled || resource.Kind != domain.ResourceKnowledgeBase {
			continue
		}
		if resource.Provider != knowledgeProvider || !knowledgeKeyPattern.MatchString(resource.Reference) {
			return nil, fmt.Errorf("unsupported knowledge base reference")
		}
		if !seen[resource.Reference] {
			keys = append(keys, resource.Reference)
			seen[resource.Reference] = true
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	if search == nil || len(keys) > knowledgeMaxDocs {
		return nil, fmt.Errorf("invalid Redis knowledge configuration")
	}
	return &knowledgeSearchTool{retriever: search, versions: keys}, nil
}

type knowledgeSearchTool struct {
	retriever KnowledgeRetriever
	versions  []string
	failed    atomic.Bool // one tool instance per Agent turn
}

func (*knowledgeSearchTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: knowledgeToolName,
		Desc: "查询当前设备授权的知识库。用户询问角色、故事、产品等专属事实时先查询；只有查询后才能判断资料是否覆盖所问事实。输入包含所问对象和事实的简短问题；普通闲聊或通用常识无需查询。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"query":   {Type: schema.String, Desc: "待检索的问题", Required: true},
			"mention": {Type: schema.String, Required: true, Desc: "查某个具体对象的属性或编号时，填写该对象的完整名称，即使不确定资料中是否存在它。如问小周的备用门禁卡编号，填备用门禁卡。持有人放在 query 中。可用 | 补充同一对象的同义词。若对象仅凭描述识别，如去年搬家时找到的那件纪念品，可补充定位该对象的独特事件短语「搬家时」。完整命名的对象只按对象名筛选。问人物关系、故事事件或描述性问题时填空字符串。多个独立对象分别查询。"},
		}),
	}, nil
}

// knowledgeHits restricts a named-object lookup to text that mentions that
// object. Queries without a name can still use semantic retrieval alone.
func knowledgeHits(docs []*schema.Document, names []string) []knowledgeHit {
	hits := make([]knowledgeHit, 0, len(docs))
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		content := strings.ToLower(doc.Content)
		if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool { return strings.Contains(content, name) }) {
			hits = append(hits, knowledgeHit{Source: doc.ID, Content: doc.Content})
		}
	}
	return hits
}

// knowledgeNames interprets the tool argument without changing the semantic
// query or the set of authorized versions.
func knowledgeNames(argument string) ([]string, error) {
	if strings.TrimSpace(argument) == "" {
		return nil, nil
	}
	names := strings.SplitN(argument, "|", 4)
	if len(names) > 3 {
		return nil, fmt.Errorf("too many knowledge object names")
	}
	for i, name := range names {
		names[i] = strings.ToLower(strings.TrimSpace(name))
		if names[i] == "" {
			return nil, fmt.Errorf("empty knowledge object name")
		}
	}
	return names, nil
}

type knowledgeHit struct {
	Source  string `json:"source"`
	Content string `json:"content"`
}

func (t *knowledgeSearchTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var input struct {
		Query   string  `json:"query"`
		Mention *string `json:"mention"`
	}
	if err := json.Unmarshal([]byte(args), &input); err != nil {
		return "", fmt.Errorf("decode knowledge query: %w", err)
	}
	if strings.TrimSpace(input.Query) == "" || len(input.Query) > maxDemoMessageLength || input.Mention == nil || len(*input.Mention) > maxDemoMessageLength {
		return "", fmt.Errorf("invalid knowledge query")
	}
	names, err := knowledgeNames(*input.Mention)
	if err != nil {
		return "", err
	}
	if t.failed.Load() {
		return knowledgeUnavailable, nil
	}
	beginToolFeedback(ctx, ToolFeedback{WaitingMessage: "我想想。", WaitingDelay: defaultToolWaitingDelay})
	stage := startExecutionStage(ctx, "rag", "Redis knowledge retrieval", fmt.Sprintf("%d authorized versions", len(t.versions)))
	readCtx, cancel := context.WithTimeout(ctx, knowledgeReadTimeout)
	defer cancel()
	docs, err := t.retriever.Retrieve(readCtx, t.versions, input.Query)
	if err == nil {
		err = readCtx.Err()
	}
	hits := knowledgeHits(docs, names)
	stage.finish(fmt.Sprintf("%d candidates, %d returned", len(docs), len(hits)), err)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		t.failed.Store(true)
		log.Warn().Err(err).Msg("demo agent knowledge retrieval unavailable")
		return knowledgeUnavailable, nil
	}
	if len(hits) == 0 {
		return knowledgeNotFound, nil
	}
	data, err := json.Marshal(hits)
	if err != nil {
		return "", err
	}
	log.Info().Str("tool", knowledgeToolName).Int("hits", len(hits)).Msg("demo agent knowledge retrieved")
	return string(data), nil
}
