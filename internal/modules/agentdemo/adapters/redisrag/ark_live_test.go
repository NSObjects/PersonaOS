package redisrag

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	redisretriever "github.com/cloudwego/eino-ext/components/retriever/redis"
	"github.com/cloudwego/eino/components/embedding"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
)

// TestArkRedisLive exercises the paid embedding endpoint and real Redis Search.
func TestArkRedisLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_ARK_LIVE") != "1" {
		t.Skip("requires explicit live test opt-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	embedder, err := NewArkEmbedder(ctx, os.Getenv("PERSONAOS_EMBEDDING_API_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	vectors, err := embedder.EmbedStrings(ctx, []string{"森林里的小动物"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 1 || len(vectors[0]) != Dimensions {
		t.Fatalf("unexpected embedding shape: %d vectors, expected one with %d dimensions", len(vectors), Dimensions)
	}
	t.Logf("Ark embedding: %d dimensions, %s", len(vectors[0]), time.Since(start))
	client := redis.NewClient(&redis.Options{
		Addr: os.Getenv("PERSONAOS_TEST_REDIS_ADDR"), Protocol: 2,
	})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	store, err := New(ctx, client, embedder)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	verifyArkRetrieval(t, ctx, store)
	probeCharacterDistances(t, ctx, store, embedder)
}

func probeCharacterDistances(t *testing.T, ctx context.Context, store *Store, embedder embedding.Embedder) {
	t.Helper()
	const filename = "character-lore-mist-lighthouse.md"
	content, err := os.ReadFile("../../../../../docs/examples/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	const distanceField = redisretriever.SortByDistanceAttributeName
	search, err := redisretriever.NewRetriever(ctx, &redisretriever.RetrieverConfig{
		Client: store.client, Index: indexName, VectorField: vectorField, TopK: topK,
		ReturnFields:      []string{contentField, corpusField, documentIDField, metadataField, distanceField},
		Embedding:         embedder,
		DocumentConverter: decodeProbeDistance,
	})
	if err != nil {
		t.Fatal(err)
	}
	queries := []string{
		"林灯 守灯徽章 识别号",
		"林灯第一次值夜班领到的那枚值班胸牌的编号是多少？",
		"林灯那把灯塔钥匙的编号是什么？",
		"舟白 守灯徽章 识别号",
		"林灯和谁住在一起，住在哪里",
		"第2集停电时，林灯用什么给回港的船指路？",
		"林灯 灯塔钥匙编号",
		"林灯的灯塔钥匙编号是多少？",
		"林灯爱吃什么？",
	}
	for _, config := range []knowledgeprocessing.Config{
		knowledgeprocessing.DefaultConfig(),
		{ChunkRunes: 180},
	} {
		version := uuid.NewString()
		docs, err := knowledgeprocessing.ProcessText(ctx, version, filename, string(content), config)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.IngestDocuments(ctx, version, docs); err != nil {
			t.Fatal(err)
		}
		logCharacterDistances(t, ctx, store, search, version, fmt.Sprintf("one-source-%d", config.ChunkRunes), queries)
	}
	version := indexProbeSources(t, ctx, store, string(content), []string{"profile.md", "episode-01.md", "episode-02.md"})
	// These forms come from actual tool calls in the character comparison.
	queries = append(queries,
		"守灯徽章识别号",
		"林灯的守灯徽章识别号",
		"林灯第一次值夜班领到的值班胸牌编号",
		"林灯和谁住在一起？住在哪里？",
		"第2集停电时林灯用什么给船指路？",
		"林灯的灯塔钥匙编号",
		"林灯的灯塔钥匙编号是什么？",
		"林灯 灯塔钥匙 编号",
		"林灯的守灯徽章识别号和第2集停电时指路的物品",
	)
	logCharacterDistances(t, ctx, store, search, version, "three-sources", queries)
	probeSimilarSources(t, ctx, store, search)
}

// probeSimilarSources checks a separate corpus with closely related documents.
func probeSimilarSources(t *testing.T, ctx context.Context, store *Store, search *redisretriever.Retriever) {
	t.Helper()
	const manual = `# 松塔实验室工作站操作说明
## 甲型
松塔实验室工作站交接前，应使用封套保护凭条并关闭设备。甲型工作站的封套编号为 RA-172。交接凭条应放在设备后方的抽屉里。
## 乙型
松塔实验室工作站交接前，应使用封套保护凭条并关闭设备。乙型工作站的封套编号为 RB-391。交接凭条应放在设备后方的抽屉里。
## 丙型
松塔实验室工作站交接前，应使用封套保护凭条并关闭设备。丙型工作站的封套编号为 RC-264。交接凭条应放在设备后方的抽屉里。`
	names := []string{"station-a.md", "station-b.md", "station-c.md"}
	version := indexProbeSources(t, ctx, store, manual, names)
	generations, err := store.resolveGenerations(ctx, []string{version})
	if err != nil {
		t.Fatal(err)
	}
	filter := "@" + corpusField + ":{" + strings.Join(generations, "|") + "}"
	for _, query := range []string{
		"甲型和乙型工作站各用什么封套编号？",
		"两台设备的收据保护袋上分别写的是什么代号？甲型，乙型。",
		"Find the two receipt sleeve identifiers, for the first and second workstations.",
		"工作站的交接凭条收在哪里？",
		"丙型工作站的钥匙编号是多少？",
	} {
		docs, err := search.Retrieve(ctx, query, redisretriever.WithFilterQuery(filter))
		if err != nil {
			t.Fatal(err)
		}
		for i, doc := range docs {
			t.Logf("similar sources query=%q rank=%d distance=%.4f a=%t b=%t c=%t", query, i+1, doc.Score(),
				strings.Contains(doc.Content, "RA-172"), strings.Contains(doc.Content, "RB-391"), strings.Contains(doc.Content, "RC-264"))
		}
	}
}

func indexProbeSources(t *testing.T, ctx context.Context, store *Store, text string, names []string) string {
	t.Helper()
	// Match the source boundaries and repeated title in the HTTP acceptance fixture.
	parts := strings.Split(text, "\n## ")
	if len(parts) != len(names)+1 {
		t.Fatalf("got %d sections, want %d", len(parts)-1, len(names))
	}
	sources := make([]domain.KnowledgeSourceRevision, 0, len(names))
	for i, name := range names {
		revision := uuid.NewString()
		body := strings.TrimSpace(parts[0]) + "\n\n## " + strings.TrimSpace(parts[i+1]) + "\n"
		docs, err := knowledgeprocessing.ProcessText(ctx, revision, name, body, knowledgeprocessing.DefaultConfig())
		if err != nil {
			t.Fatal(err)
		}
		if err := store.IngestDocuments(ctx, revision, docs); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, domain.KnowledgeSourceRevision{
			SourceID: uuid.NewString(), Revision: revision, Name: name,
			ContentSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body))),
		})
	}
	version := uuid.NewString()
	if err := store.ComposeSourceVersion(ctx, version, sources); err != nil {
		t.Fatal(err)
	}
	return version
}

func logCharacterDistances(t *testing.T, ctx context.Context, store *Store, search *redisretriever.Retriever, version, layout string, queries []string) {
	t.Helper()
	generations, err := store.resolveGenerations(ctx, []string{version})
	if err != nil {
		t.Fatal(err)
	}
	filter := "@" + corpusField + ":{" + strings.Join(generations, "|") + "}"
	for _, query := range queries {
		hits, err := search.Retrieve(ctx, query, redisretriever.WithFilterQuery(filter))
		if err != nil {
			t.Fatal(err)
		}
		for rank, hit := range hits {
			t.Logf("character distance layout=%s query=%q rank=%d distance=%.4f badge=%t relation=%t bell=%t",
				layout, query, rank+1, hit.Score(), strings.Contains(hit.Content, "WG-4826"),
				strings.Contains(hit.Content, "林栀住在白阶灯塔"), strings.Contains(hit.Content, "铜铃"))
		}
	}
}

func decodeProbeDistance(ctx context.Context, raw redis.Document) (*schema.Document, error) {
	doc, err := decodeDocument(ctx, raw)
	if err != nil {
		return nil, err
	}
	distance, err := strconv.ParseFloat(raw.Fields[redisretriever.SortByDistanceAttributeName], 64)
	if err != nil {
		return nil, fmt.Errorf("decode probe distance: %w", err)
	}
	return doc.WithScore(distance), nil
}

func verifyArkRetrieval(t *testing.T, ctx context.Context, store *Store) {
	t.Helper()
	allowed, denied := uuid.NewString(), uuid.NewString()
	const fact = "EM-5831"
	const privateFact = "PRIVATE-002"
	text := "星光船的船长是一位叫阿木的探险家。船长的专属通行证编号为 " + fact +
		"。\n\n小兔子喜欢吃胡萝卜。\n\n森林深处有一条河。\n\n春天的花园开满鲜花。"
	start := time.Now()
	if err := store.IngestText(ctx, allowed, text); err != nil {
		t.Fatal(err)
	}
	t.Logf("Ark vector ingestion (4 chunks): %s", time.Since(start))
	if err := store.IngestText(ctx, denied, "星光船船长的通行证编号为 "+privateFact+"。"); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	docs, err := store.Retrieve(ctx, []string{allowed}, "阿木的身份凭证号码是多少？")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) == 0 || !strings.Contains(docs[0].Content, fact) {
		t.Fatalf("semantic retrieval did not rank the target first: %+v", docs)
	}
	for _, doc := range docs {
		if strings.Contains(doc.Content, privateFact) {
			t.Fatal("unauthorized corpus leaked")
		}
	}
	t.Logf("Ark query embedding + Redis retrieval: %s; correct top-1 and corpus isolation", time.Since(start))
}
