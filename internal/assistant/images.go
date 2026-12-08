package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Attachment is a file of a chat message. After the hub's checks only images are left:
// Data is base64 and Type their media type.
type Attachment struct {
	Name string `json:"name"`
	Text string `json:"text,omitempty"`
	Type string `json:"type,omitempty"`
	Data string `json:"data,omitempty"`
}

func (m Message) empty() bool { return strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 }

// model names that say they see images, for endpoints that can't be asked
var visionName = regexp.MustCompile(`(?i)vision|llava|moondream|minicpm-v|[-_.]vl\b|qwen.*vl|gpt-4o|gpt-4\.1|gpt-5|claude|gemini|gemma-?3|pixtral|llama-?4`)

// AcceptsImages reports whether the chosen model takes images. Ollama is asked; the
// hosted providers' current models all do.
func AcceptsImages(ctx context.Context, c Config) bool {
	if c.Model == "" {
		c.Model = DefaultModel[c.Provider]
	}
	switch c.Provider {
	case ProviderAnthropic, ProviderGemini:
		return true
	case ProviderOpenAI:
		return !strings.HasPrefix(c.Model, "gpt-3.5") && !strings.HasPrefix(c.Model, "o1-mini") && !strings.HasPrefix(c.Model, "o3-mini")
	case ProviderOllama:
		if caps, ok := ollamaCapabilities(ctx, c); ok {
			return slices.Contains(caps, "vision")
		}
	}
	return visionName.MatchString(c.Model)
}

func ollamaCapabilities(ctx context.Context, c Config) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	base := strings.TrimSuffix(strings.TrimSuffix(BaseURL(c.Provider, c.BaseURL), "/"), "/v1")
	body, _ := json.Marshal(map[string]string{"model": c.Model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/show", bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	if name, value := c.authHeader(); name != "" {
		req.Header.Set(name, value)
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	var out struct {
		Capabilities []string `json:"capabilities"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&out) != nil || len(out.Capabilities) == 0 {
		return nil, false // an older Ollama
	}
	return out.Capabilities, true
}
