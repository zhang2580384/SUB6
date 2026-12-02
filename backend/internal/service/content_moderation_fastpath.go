package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
)

const (
	moderationDirectMaxIdleConns        = 256
	moderationDirectMaxIdleConnsPerHost = 128
	moderationProxyMaxIdleConns         = 128
	moderationProxyMaxIdleConnsPerHost  = 64
	moderationIdleConnTimeout           = 90 * time.Second
	maxModerationAPIResponseBytes       = 1 << 20 // 1 MiB

	moderationCleanCacheShards      = 16
	moderationCleanCacheMaxPerShard = 512 // 总上限 8192 条
	defaultModerationCleanCacheTTL  = 5 * time.Minute
)

var (
	defaultModerationHTTPClientOnce sync.Once
	defaultModerationHTTPClientInst *http.Client
)

func sharedModerationDirectHTTPClient() *http.Client {
	defaultModerationHTTPClientOnce.Do(func() {
		var transport http.RoundTripper
		if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
			cloned := base.Clone()
			cloned.MaxIdleConns = moderationDirectMaxIdleConns
			cloned.MaxIdleConnsPerHost = moderationDirectMaxIdleConnsPerHost
			cloned.IdleConnTimeout = moderationIdleConnTimeout
			cloned.ForceAttemptHTTP2 = true
			transport = cloned
		}
		defaultModerationHTTPClientInst = servertiming.InstrumentClient(&http.Client{
			Transport: transport,
		})
	})
	return defaultModerationHTTPClientInst
}

func buildModerationProxyHTTPClient(proxyURL string) (*http.Client, error) {
	client, err := httpclient.GetClient(httpclient.Options{
		ProxyURL:            proxyURL,
		MaxIdleConns:        moderationProxyMaxIdleConns,
		MaxIdleConnsPerHost: moderationProxyMaxIdleConnsPerHost,
	})
	if err != nil {
		return nil, fmt.Errorf("build moderation proxy client: %w", err)
	}
	return client, nil
}

type moderationCleanEntry struct {
	evalDigest [sha256.Size]byte
	expiresAt  int64
}

type moderationCleanShard struct {
	mu      sync.Mutex
	entries map[string]moderationCleanEntry
}

type moderationCleanCache struct {
	shards [moderationCleanCacheShards]moderationCleanShard
}

func computeModerationEvalDigest(cfg *ContentModerationConfig) [sha256.Size]byte {
	if cfg == nil {
		return [sha256.Size]byte{}
	}
	// JSON uses exact float representations and deterministic map-key ordering.
	// Include effective runtime endpoints as well as category, credential and
	// account policy. Only this digest is cached; configuration is never logged.
	encoded, err := json.Marshal(struct {
		Config       *ContentModerationConfig
		KeyEndpoints map[string]string
		RulesVersion string
	}{cfg, cfg.APIKeyBaseURLs, "sub6-moderation-v2"})
	if err != nil {
		return [sha256.Size]byte{}
	}
	return sha256.Sum256(encoded)
}

func moderationCleanShardIndex(hashText string) uint32 {
	h := fnv.New32a()
	_, _ = io.WriteString(h, hashText)
	return h.Sum32() % moderationCleanCacheShards
}

func (s *ContentModerationService) getOrInitCleanCache() *moderationCleanCache {
	if cache := s.cleanCache.Load(); cache != nil {
		return cache
	}
	created := &moderationCleanCache{}
	if s.cleanCache.CompareAndSwap(nil, created) {
		return created
	}
	return s.cleanCache.Load()
}

func (s *ContentModerationService) lookupCleanInputCache(hashText string, evalDigest [sha256.Size]byte) bool {
	if s == nil || hashText == "" {
		return false
	}
	cache := s.cleanCache.Load()
	if cache == nil {
		return false
	}
	now := time.Now().UnixNano()
	shard := &cache.shards[moderationCleanShardIndex(hashText)]
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if len(shard.entries) == 0 {
		return false
	}
	entry, ok := shard.entries[hashText]
	if !ok {
		return false
	}
	if entry.evalDigest != evalDigest || now >= entry.expiresAt {
		delete(shard.entries, hashText)
		return false
	}
	return true
}

func (s *ContentModerationService) storeCleanInputCache(hashText string, evalDigest [sha256.Size]byte) {
	if s == nil || hashText == "" {
		return
	}
	ttl := defaultModerationCleanCacheTTL
	if s.cleanCacheTTL > 0 {
		ttl = s.cleanCacheTTL
	}
	now := time.Now()
	nowNano := now.UnixNano()
	expiresAt := now.Add(ttl).UnixNano()

	cache := s.getOrInitCleanCache()
	shard := &cache.shards[moderationCleanShardIndex(hashText)]
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if shard.entries == nil {
		shard.entries = make(map[string]moderationCleanEntry, 32)
	}
	if len(shard.entries) >= moderationCleanCacheMaxPerShard {
		var oldestKey string
		var oldestExp int64
		for k, v := range shard.entries {
			if v.expiresAt <= nowNano || v.evalDigest != evalDigest {
				delete(shard.entries, k)
				continue
			}
			if oldestKey == "" || v.expiresAt < oldestExp {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if len(shard.entries) >= moderationCleanCacheMaxPerShard && oldestKey != "" {
			delete(shard.entries, oldestKey)
		}
	}
	shard.entries[hashText] = moderationCleanEntry{
		evalDigest: evalDigest,
		expiresAt:  expiresAt,
	}
}

func hasMutableExternalModerationImage(images []string) bool {
	for _, img := range images {
		trimmed := strings.TrimSpace(img)
		if trimmed == "" {
			continue
		}
		if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "data:") {
			continue
		}
		return true
	}
	return false
}

func zeroCopyModerationInputHash(in ContentModerationInput) string {
	h := sha256.New()
	_, _ = io.WriteString(h, "text:")
	_, _ = io.WriteString(h, in.Text)
	if len(in.Images) > 0 {
		imgHasher := sha256.New()
		var imgSum [sha256.Size]byte
		var hexBuf [sha256.Size * 2]byte
		for _, image := range in.Images {
			imgHasher.Reset()
			_, _ = io.WriteString(imgHasher, image)
			imgHasher.Sum(imgSum[:0])
			hex.Encode(hexBuf[:], imgSum[:])
			_, _ = io.WriteString(h, "\nimage:")
			_, _ = h.Write(hexBuf[:])
		}
	}
	var totalSum [sha256.Size]byte
	h.Sum(totalSum[:0])
	return hex.EncodeToString(totalSum[:])
}
