package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/tmc/langchaingo/llms"
)

// Responses may repeat a public summary at four levels (delta, part, item,
// response). Never display encrypted_content or other opaque reasoning fields.
type responseSummaryPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responseDisplay struct {
	ctx   context.Context
	cfg   llms.CallOptions
	parts map[[2]int]*strings.Builder
}

func newResponseDisplay(ctx context.Context, cfg llms.CallOptions) *responseDisplay {
	return &responseDisplay{ctx: ctx, cfg: cfg, parts: make(map[[2]int]*strings.Builder)}
}

func (d *responseDisplay) summary(index, part int, text string, delta bool) error {
	if text == "" || d.cfg.StreamingReasoningFunc == nil {
		return nil
	}
	key := [2]int{index, part}
	b := d.parts[key]
	prefix := ""
	if b == nil {
		if len(d.parts) > 0 {
			prefix = "\n\n"
		}
		b = &strings.Builder{}
		d.parts[key] = b
	} else if !delta {
		suffix, ok := strings.CutPrefix(text, b.String())
		if !ok || suffix == "" {
			return nil
		}
		text = suffix
	}
	b.WriteString(text)
	return emitAIChunk(d.ctx, d.cfg, prefix+text, "")
}

func (d *responseDisplay) item(index int, item aiResponseItem) error {
	if item.Type == "reasoning" {
		for j, p := range item.Summary {
			if p.Type == "summary_text" {
				if err := d.summary(index, j, p.Text, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Emit only missing suffixes. A JSON-only gateway can still supply ordered
// messages and summary items even when the request asked for a stream.
func (d *responseDisplay) complete(result aiResponseResult, streamed string) error {
	var items []aiResponseItem
	if len(result.Output) == 0 {
		return nil
	}
	if err := json.Unmarshal(result.Output, &items); err != nil {
		return err
	}
	matches := true
	for i, item := range items {
		if err := d.item(i, item); err != nil {
			return err
		}
		if item.Type != "message" || !matches {
			continue
		}
		for _, p := range item.Content {
			text := p.Text
			if p.Type == "refusal" {
				text = p.Refusal
			} else if p.Type != "output_text" {
				continue
			}
			if rest, ok := strings.CutPrefix(streamed, text); ok {
				streamed = rest
				continue
			}
			suffix, ok := strings.CutPrefix(text, streamed)
			if !ok {
				matches = false
				break
			}
			streamed = ""
			if err := emitAIChunk(d.ctx, d.cfg, "", suffix); err != nil {
				return err
			}
		}
	}
	return nil
}
