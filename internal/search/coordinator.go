// Package search aggregates static commands and independent plugin providers.
package search

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image/png"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"sinan/internal/inputmatch"
	"sinan/internal/kernel"
	"sinan/internal/paste"
	protocol "sinan/packages/plugin-protocol"
)

type Backend interface {
	Snapshot() kernel.Snapshot
	QueryProvider(context.Context, string, protocol.SearchParams) (protocol.SearchResult, error)
}

type Item struct {
	Icon       string  `json:"icon,omitempty"`
	PasteID    string  `json:"pasteId,omitempty"`
	Key        string  `json:"key"`
	PluginID   string  `json:"pluginId"`
	ProviderID string  `json:"providerId"`
	CommandID  string  `json:"commandId"`
	Input      string  `json:"input"`
	Title      string  `json:"title"`
	Subtitle   string  `json:"subtitle"`
	Kind       string  `json:"kind"`
	Score      float64 `json:"score"`
}

type Update struct {
	QueryID  string   `json:"queryId"`
	Items    []Item   `json:"items"`
	Pending  int      `json:"pending"`
	Failures []string `json:"failures"`
	Done     bool     `json:"done"`
}

// DefaultCoalesceWindow bounds how long the coordinator waits before emitting
// an incomplete first frame when dynamic providers are active. Fast local
// providers finish inside this window and publish as a single final update.
const DefaultCoalesceWindow = 35 * time.Millisecond

type Coordinator struct {
	Backend Backend
	// MatchTrustedText is supplied by the host for bundled components.
	MatchTrustedText func(kernel.PluginInfo, string) (Item, bool)
	// CoalesceWindow delays the first emission when dynamic providers are active.
	// Zero disables coalescing and emits static results immediately.
	CoalesceWindow time.Duration
}
type usageRanker interface {
	UsageBoost(pluginID, commandID, input string) float64
}
type searchSnapshotter interface {
	SearchSnapshot() []kernel.PluginInfo
}
type availabilityChecker interface {
	AvailablePlugins() map[string]bool
}

func (c *Coordinator) plugins() []kernel.PluginInfo {
	if fast, ok := c.Backend.(searchSnapshotter); ok {
		return fast.SearchSnapshot()
	}
	return c.Backend.Snapshot().Plugins
}

func (c *Coordinator) availablePlugins() map[string]bool {
	if fast, ok := c.Backend.(availabilityChecker); ok {
		return fast.AvailablePlugins()
	}
	plugins := c.Backend.Snapshot().Plugins
	available := make(map[string]bool, len(plugins))
	for _, plugin := range plugins {
		available[plugin.ID] = !plugin.Disabled
	}
	return available
}

var itemID = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

type provider struct {
	plugin kernel.PluginInfo
	id     string
}

func (c *Coordinator) Query(ctx context.Context, queryID, query string, emit func(Update)) {
	rawInput := query
	if len(rawInput) <= inputmatch.MaxInputBytes {
		query = strings.TrimSpace(query)
	}
	if len(rawInput) > inputmatch.MaxInputBytes || query == "" {
		if ctx.Err() == nil {
			emit(Update{QueryID: queryID, Items: []Item{}, Failures: []string{}, Done: true})
		}
		return
	}
	matcher := inputmatch.NewQuery(rawInput)
	plugins := c.plugins()
	results := map[string]Item{}
	providers := []provider{}
	for _, plugin := range plugins {
		if ctx.Err() != nil {
			return
		}
		if plugin.Disabled {
			continue
		}
		if c.MatchTrustedText != nil {
			if item, ok := c.MatchTrustedText(plugin, rawInput); ok {
				results[item.Key] = item
			}
		}
		for _, command := range plugin.Commands {
			if command.SearchOnly {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			fields := append([]string{plugin.Name, command.Title}, command.Keywords...)
			contentMatched := matcher.MatchAny(command.InputMatchers)
			nameMatched := len(query) <= 4096 && commandTextMatches(fields, query)
			if !contentMatched && !nameMatched {
				continue
			}
			score := .85
			input := ""
			if contentMatched {
				input = rawInput
				score = command.ContentMatchScore()
				if nameMatched {
					score = max(score, .85)
				}
			}
			if strings.EqualFold(command.Title, query) {
				score = 1
			}
			key := plugin.ID + "/$commands/" + command.ID
			results[key] = Item{Key: key, PluginID: plugin.ID, ProviderID: "$commands", CommandID: command.ID, Input: input, Title: command.Title, Subtitle: plugin.Name, Kind: plugin.Kind, Score: score}
		}
		for _, p := range plugin.SearchProviders {
			if len(query) > 4096 {
				continue
			}
			if utf8.RuneCountInString(query) < p.MinLength || !strings.HasPrefix(strings.ToLower(query), strings.ToLower(p.Prefix)) {
				continue
			}
			if len(providers) < 32 {
				providers = append(providers, provider{plugin: plugin, id: p.ID})
			}
		}
	}
	var mu sync.Mutex
	pending := len(providers)
	failures := []string{}
	flushed := false
	publish := func(available map[string]bool) {
		if ctx.Err() != nil {
			return
		}
		if available == nil {
			available = c.availablePlugins()
		}
		items := make([]Item, 0, len(results))
		for _, item := range results {
			if !available[item.PluginID] {
				continue
			}
			if ranker, ok := c.Backend.(usageRanker); ok {
				item.Score = min(1, item.Score+max(0, min(.025, ranker.UsageBoost(item.PluginID, item.CommandID, item.Input))))
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].Score != items[j].Score {
				return items[i].Score > items[j].Score
			}
			if items[i].Title != items[j].Title {
				return items[i].Title < items[j].Title
			}
			return items[i].Key < items[j].Key
		})
		if len(items) > 100 {
			items = items[:100]
		}
		emit(Update{QueryID: queryID, Items: items, Pending: pending, Failures: append([]string{}, failures...), Done: pending == 0})
	}
	if len(providers) == 0 {
		publish(nil)
		return
	}
	if c.CoalesceWindow <= 0 {
		flushed = true
		publish(nil)
	}
	var wg sync.WaitGroup
	for _, p := range providers {
		wg.Go(func() {
			result, err := c.Backend.QueryProvider(ctx, p.plugin.ID, protocol.SearchParams{ProviderID: p.id, Query: query, Limit: 20})
			mu.Lock()
			defer mu.Unlock()
			pending--
			if ctx.Err() != nil {
				return
			}
			available := c.availablePlugins()
			if !available[p.plugin.ID] {
				if flushed || pending == 0 {
					flushed = true
					publish(available)
				}
				return
			}
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s/%s 查询失败", p.plugin.ID, p.id))
				if flushed || pending == 0 {
					flushed = true
					publish(available)
				}
				return
			}
			allowed := map[string]bool{}
			for _, command := range p.plugin.Commands {
				allowed[command.ID] = true
			}
			if len(result.Items) > 20 {
				result.Items = result.Items[:20]
			}
			seen := map[string]bool{}
			for _, item := range result.Items {
				if !itemID.MatchString(item.ID) || seen[item.ID] || !allowed[item.CommandID] || strings.TrimSpace(item.Title) == "" || len(item.Title) > 256 || len(item.Subtitle) > 512 || len(item.Input) > 64<<10 || math.IsNaN(item.Score) || math.IsInf(item.Score, 0) {
					continue
				}
				seen[item.ID] = true
				key := p.plugin.ID + "/" + p.id + "/" + item.ID
				results[key] = Item{Icon: validatedIcon(item.Icon), Key: key, PluginID: p.plugin.ID, ProviderID: p.id, CommandID: item.CommandID, Input: item.Input, Title: item.Title, Subtitle: item.Subtitle, Kind: p.plugin.Kind, Score: max(0, min(.8, item.Score))}
			}
			if flushed || pending == 0 {
				flushed = true
				publish(available)
			}
		})
	}
	if c.CoalesceWindow <= 0 {
		wg.Wait()
		return
	}
	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()
	timer := time.NewTimer(c.CoalesceWindow)
	defer timer.Stop()
	select {
	case <-allDone:
		mu.Lock()
		if !flushed {
			flushed = true
			publish(nil)
		}
		mu.Unlock()
	case <-ctx.Done():
		<-allDone
	case <-timer.C:
		mu.Lock()
		if !flushed {
			flushed = true
			publish(nil)
		}
		mu.Unlock()
		<-allDone
	}
}

var iconValidationCache = struct {
	sync.Mutex
	values map[[32]byte]bool
}{values: make(map[[32]byte]bool)}

// Icons cannot make network requests or load arbitrary plugin/host resources.
func validatedIcon(value string) string {
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(value, prefix) || len(value) > 24<<10 {
		return ""
	}
	digest := sha256.Sum256([]byte(value))
	iconValidationCache.Lock()
	valid, ok := iconValidationCache.values[digest]
	iconValidationCache.Unlock()
	if ok {
		if valid {
			return value
		}
		return ""
	}
	valid = false
	if data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, prefix)); err == nil {
		if config, err := png.DecodeConfig(bytes.NewReader(data)); err == nil && config.Width >= 1 && config.Height >= 1 && config.Width <= 128 && config.Height <= 128 {
			valid = true
		}
	}
	iconValidationCache.Lock()
	if len(iconValidationCache.values) >= 1024 {
		clear(iconValidationCache.values)
	}
	iconValidationCache.values[digest] = valid
	iconValidationCache.Unlock()
	if !valid {
		return ""
	}
	return value
}

// QueryPaste evaluates only declared content matchers. Keyword filtering is
// applied to this result set in the Shell, never by querying unrelated commands.
func (c *Coordinator) QueryPaste(ctx context.Context, queryID, pasteID string, content *paste.Content, emit func(Update)) {
	items := make([]Item, 0)
	if content == nil {
		if ctx.Err() == nil {
			emit(Update{QueryID: queryID, Done: true, Items: []Item{}})
		}
		return
	}
	text, isText := content.Text()
	matcher := inputmatch.NewQuery(text)
	remaining := inputmatch.MaxQueryMatchers
	for _, plugin := range c.plugins() {
		if plugin.Disabled {
			continue
		}
		if isText && c.MatchTrustedText != nil {
			if item, ok := c.MatchTrustedText(plugin, text); ok {
				items = append(items, item)
			}
		}
		for _, command := range plugin.Commands {
			if ctx.Err() != nil {
				return
			}
			if command.SearchOnly {
				continue
			}
			matched := false
			if isText {
				matched = matcher.MatchAny(command.InputMatchers)
			} else {
				for _, rule := range command.InputMatchers {
					if remaining <= 0 {
						break
					}
					remaining--
					if rule.Kind == "image" {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
			items = append(items, Item{Key: plugin.ID + "/$commands/" + command.ID, PluginID: plugin.ID, ProviderID: "$commands", CommandID: command.ID, PasteID: pasteID, Title: command.Title, Subtitle: plugin.Name, Kind: plugin.Kind, Score: command.ContentMatchScore()})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		if items[i].Title != items[j].Title {
			return items[i].Title < items[j].Title
		}
		return items[i].Key < items[j].Key
	})
	available := c.availablePlugins()
	filtered := items[:0]
	for _, item := range items {
		if available[item.PluginID] {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	if len(items) > 100 {
		items = items[:100]
	}
	if ctx.Err() == nil {
		emit(Update{QueryID: queryID, Items: items, Done: true, Failures: []string{}})
	}
}
