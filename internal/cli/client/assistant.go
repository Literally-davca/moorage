package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Assistant in the terminal (moorage ask, TUI panel): the same chat endpoint, tools and
// limits as the web panel. Changes the assistant proposes are drafts decided by an admin.

// AskMessage is one turn of the conversation.
type AskMessage struct {
	Role string `json:"role"` // user | assistant
	Text string `json:"text"`
}

// AskRequest is the body of POST /api/assistant/chat.
type AskRequest struct {
	Messages []AskMessage `json:"messages"`
	Context  struct {
		Origin string `json:"origin"`
		HostID string `json:"hostId,omitempty"`
		Stack  string `json:"stack,omitempty"`
	} `json:"context"`
	Allow    []string `json:"allow,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Model    string   `json:"model,omitempty"`
}

// AskAction is a change the assistant proposed (DraftID > 0, not Done) or made (Done).
type AskAction struct {
	DraftID int64    `json:"draftId,omitempty"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Host    string   `json:"host,omitempty"`
	Stack   string   `json:"stack,omitempty"`
	Diff    string   `json:"diff,omitempty"`
	Done    bool     `json:"done,omitempty"`
	Result  string   `json:"result,omitempty"`
	Undo    string   `json:"undo,omitempty"`
	Impact  string   `json:"impact,omitempty"`
	Widens  []string `json:"widens,omitempty"`
	Removes []string `json:"removes,omitempty"`
}

// AskEvent is one server-sent event of a chat answer.
type AskEvent struct {
	Type       string     `json:"type"` // model | delta | text | thinking | tool | tool_done | action | permission | choice | error | done
	Text       string     `json:"text,omitempty"`
	Streamed   bool       `json:"streamed,omitempty"`
	Tool       string     `json:"tool,omitempty"`
	Label      string     `json:"label,omitempty"`
	Target     string     `json:"target,omitempty"`
	Failed     bool       `json:"failed,omitempty"`
	Action     *AskAction `json:"action,omitempty"`
	Permission string     `json:"permission,omitempty"`
	Choice     *struct {
		Question string   `json:"question"`
		Options  []string `json:"options"`
	} `json:"choice,omitempty"`
	Links []struct {
		Service string `json:"service"`
		URL     string `json:"url"`
	} `json:"links,omitempty"`
	Code      string `json:"code,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Model     string `json:"model,omitempty"`
	InTokens  int64  `json:"inTokens,omitempty"`
	OutTokens int64  `json:"outTokens,omitempty"`
}

// Origin is the base URL links in answers should start with ("" over the local socket).
func (c *Client) Origin() string {
	if c.isUnix {
		return ""
	}
	return strings.TrimRight(c.baseURL, "/")
}

// AssistantChat sends the conversation and calls on for every event until the answer ends.
// The stream has no overall timeout (answers with tools take minutes); cancel ctx to stop.
func (c *Client) AssistantChat(ctx context.Context, req AskRequest, on func(AskEvent)) error {
	if req.Context.Origin == "" {
		req.Context.Origin = c.Origin()
	}
	buf, err := json.Marshal(req)
	if err != nil {
		return err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/assistant/chat", bytes.NewReader(buf))
	if err != nil {
		return err
	}
	hreq.Header.Set("X-Moorage", "1")
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		hreq.Header.Set("Authorization", "Bearer "+c.token)
	}
	stream := &http.Client{Transport: c.httpClient.Transport} // no Timeout: it would cut the stream
	resp, err := stream.Do(hreq)
	if err != nil {
		if c.isUnix {
			return fmt.Errorf("cannot reach Moorage at %s (%w)", c.socketPath, err)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return decodeAPIError(resp)
	}
	return readSSE(resp.Body, on)
}

// readSSE parses "data: {json}" lines; other SSE fields are ignored.
func readSSE(r interface{ Read([]byte) (int, error) }, on func(AskEvent)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev AskEvent
		if err := json.Unmarshal([]byte(line[len("data: "):]), &ev); err != nil {
			continue
		}
		on(ev)
	}
	return sc.Err()
}

// DecideDraft applies or rejects a proposal (admin token).
func (c *Client) DecideDraft(ctx context.Context, id int64, apply bool) error {
	verb := "reject"
	if apply {
		verb = "apply"
	}
	return c.Post(ctx, fmt.Sprintf("/api/assistant/actions/%d/%s", id, verb), map[string]any{}, nil)
}
