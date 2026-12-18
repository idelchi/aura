package openai

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"github.com/tmaxmax/go-sse"
)

// Fantasy only emits reasoning deltas for summaries. Local Responses servers
// stream reasoning text instead. Adapt just the delta, leaving item boundaries,
// tool events and terminal usage to Fantasy.
func reasoningStream(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err == nil && res.StatusCode == http.StatusOK && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		res.Body = &reasoningBody{Decoder: ssestream.NewDecoder(res)}
	}
	return res, err
}

type reasoningBody struct {
	ssestream.Decoder
	pending bytes.Buffer
}

func (b *reasoningBody) Read(p []byte) (int, error) {
	if b.pending.Len() > 0 {
		return b.pending.Read(p)
	}
	if !b.Next() {
		if err := b.Err(); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}

	event := b.Event()
	if gjson.GetBytes(event.Data, "type").Str == "response.reasoning_text.delta" {
		event.Type = "response.reasoning_summary_text.delta"
		data, err := sjson.SetBytes(event.Data, "type", event.Type)
		if err != nil {
			return 0, err
		}
		event.Data = data
	}

	var msg sse.Message
	if event.Type != "" {
		typ, err := sse.NewType(event.Type)
		if err != nil {
			return 0, err
		}
		msg.Type = typ
	}
	msg.AppendData(string(event.Data))
	if _, err := msg.WriteTo(&b.pending); err != nil {
		return 0, err
	}
	return b.pending.Read(p)
}
