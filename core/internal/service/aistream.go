package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/tmc/langchaingo/llms"
)

const maxAIEventBytes = 4 << 20

// consumeAIEvents returns at the protocol's terminal event, not the HTTP EOF.
// An EOF without a terminal event is interrupted, even if it follows a proxy's [DONE].
func consumeAIEvents(r io.Reader, handle func(event string, data []byte) (done bool, err error)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxAIEventBytes)
	var data []byte
	var event string
	first := true
	for scanner.Scan() {
		line := scanner.Bytes()
		if first {
			line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
			first = false
		}
		if len(line) == 0 {
			if len(data) > 0 {
				if len(bytes.TrimSpace(data)) > 0 {
					done, err := handle(event, data[:len(data)-1])
					if done || err != nil {
						return err
					}
				}
				data = data[:0]
			}
			event = ""
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			event = string(value)
		case "data":
			if len(data)+len(value)+1 > maxAIEventBytes {
				return fmt.Errorf("模型流单个事件超过 %d MiB", maxAIEventBytes>>20)
			}
			data = append(data, value...)
			data = append(data, '\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	// Some compatible gateways omit the final blank line. Accept a complete
	// terminal payload buffered at a clean EOF, not a truncated event on read error.
	if len(bytes.TrimSpace(data)) > 0 {
		done, err := handle(event, data[:len(data)-1])
		if done || err != nil {
			return err
		}
	}
	return io.ErrUnexpectedEOF
}

func aiEventStream(resp *http.Response) bool {
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return media == "text/event-stream"
}

type aiProviderError struct {
	Code    string `json:"code"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *aiProviderError) failure(fallback string) error {
	if e == nil || (e.Message == "" && e.Code == "" && e.Type == "") {
		return errWrapAI(fallback)
	}
	detail := strings.TrimSpace(e.Message)
	if detail == "" {
		detail = e.Code
	}
	if detail == "" {
		detail = e.Type
	}
	return errWrapAI(fallback + "：" + truncText(maskSensitive(detail), 1500))
}

type aiSummaryRejected struct{ error }

func (d *aiHTTPDoer) postModel(ctx context.Context, endpoint string, payload any, streaming bool, headers map[string]string) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := d.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		rejection := errWrapAI(fmt.Sprintf("模型 HTTP %d：%s", resp.StatusCode, maskSensitive(string(raw))))
		if (resp.StatusCode == 400 || resp.StatusCode == 422) && isAISummaryRejection(raw) {
			return nil, aiSummaryRejected{rejection}
		}
		return nil, rejection
	}
	return resp, nil
}

// Only renegotiate explicit parameter errors received before generation.
func isAISummaryRejection(raw []byte) bool {
	msg := strings.ToLower(string(raw))
	if !strings.Contains(msg, "reasoning") || !strings.Contains(msg, "summary") {
		return false
	}
	for _, indication := range []string{"unsupported", "not support", "unknown parameter", "unrecognized", "extra_forbidden", "extra inputs are not permitted"} {
		if strings.Contains(msg, indication) {
			return true
		}
	}
	return false
}

func emitAIChunk(ctx context.Context, cfg llms.CallOptions, reasoning, text string) error {
	if reasoning == "" && text == "" {
		return nil
	}
	if cfg.StreamingReasoningFunc != nil {
		return cfg.StreamingReasoningFunc(ctx, []byte(reasoning), []byte(text))
	}
	if cfg.StreamingFunc != nil && text != "" {
		return cfg.StreamingFunc(ctx, []byte(text))
	}
	return nil
}

// Tool arguments must form a complete JSON object before entering the tool loop.
func aiToolArguments(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{' && json.Valid(raw)
}
