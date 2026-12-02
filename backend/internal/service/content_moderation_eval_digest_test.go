//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModerationEvalDigestIncludesExactEffectivePolicy(t *testing.T) {
	proxyID := int64(7)
	base := &ContentModerationConfig{
		Engine: "typesafe", BaseURL: "https://audit.invalid/v1", Model: "safe-v1", ProxyID: &proxyID,
		APIKeys: []string{"fixture-key"}, APIKeyBaseURLs: map[string]string{"key-hash-a": "https://regional.invalid/v1"},
		Thresholds:         map[string]float64{"violence": 0.12345671},
		CategorySettings:   map[string]ContentModerationCategorySetting{"jailbreak": {Enabled: true}},
		ExcludedAccountIDs: []int64{9}, UpstreamAccountScope: ModerationUpstreamSelected,
		UpstreamAccountIDs: []int64{11}, ModelFilter: ContentModerationModelFilter{Type: ContentModerationModelFilterInclude, Models: []string{"gpt-fixture"}},
	}
	want := computeModerationEvalDigest(base)

	threshold := *base
	threshold.Thresholds = map[string]float64{"violence": 0.12345672}
	require.NotEqual(t, want, computeModerationEvalDigest(&threshold), "sub-micro threshold updates must invalidate clean results")

	endpoint := *base
	endpoint.APIKeyBaseURLs = map[string]string{"key-hash-a": "https://other.invalid/v1"}
	require.NotEqual(t, want, computeModerationEvalDigest(&endpoint), "per-key runtime endpoint updates must invalidate clean results")

	category := *base
	category.CategorySettings = map[string]ContentModerationCategorySetting{"jailbreak": {Enabled: false}}
	require.NotEqual(t, want, computeModerationEvalDigest(&category), "category policy updates must invalidate clean results")

	proxy := *base
	otherProxy := int64(8)
	proxy.ProxyID = &otherProxy
	require.NotEqual(t, want, computeModerationEvalDigest(&proxy), "proxy selection changes must invalidate clean results")

	mapOrder := *base
	mapOrder.Thresholds = map[string]float64{"self_harm": 0.9, "violence": 0.12345671}
	mapOrderReordered := *base
	mapOrderReordered.Thresholds = map[string]float64{"violence": 0.12345671, "self_harm": 0.9}
	require.Equal(t, computeModerationEvalDigest(&mapOrder), computeModerationEvalDigest(&mapOrderReordered), "equivalent map values must hash deterministically")
}
