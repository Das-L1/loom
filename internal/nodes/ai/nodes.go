// Package ai registers nodes for local AI pipelines: prompt routing, edge
// vision and speech-to-text.
package ai

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/Das-L1/loom/internal/drivers/hostexec"
	"github.com/Das-L1/loom/internal/drivers/ollama"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// modelOption offers the models actually present on the detected server rather
// than a hardcoded list, so the dropdown reflects what will really run.
//
// It is a combo rather than a plain select: a graph should be able to name a
// model that has not been pulled yet, or one on a server the editor is not
// currently talking to.
func modelOption() registry.Option {
	return registry.Option{
		ID: "model", Name: "Model", Kind: registry.OptCombo, Default: "",
		DynamicChoices: func(ctx context.Context) []registry.Choice {
			// Asked of the server directly rather than read from the last
			// scan, so a model pulled a minute ago appears without restarting
			// the editor. The probe's finding is the fallback.
			if c, err := ollama.New(""); err == nil {
				if models, err := c.Models(ctx); err == nil && len(models) > 0 {
					return choicesOf(models)
				}
			}
			return choicesOf(probe.Current().Ollama.Models)
		},
	}
}

func choicesOf(values []string) []registry.Choice {
	out := make([]registry.Choice, 0, len(values))
	for _, v := range values {
		out = append(out, registry.Choice{Value: v, Label: v})
	}
	return out
}

// model resolves which model to use, falling back to the first one the host
// holds so a freshly dropped node runs without configuration.
func model(rc registry.RunCtx) (string, error) {
	if m := strings.TrimSpace(rc.Opt("model").String()); m != "" {
		return m, nil
	}
	models := probe.Current().Ollama.Models
	if len(models) == 0 {
		return "", fmt.Errorf("no model selected and none are pulled on the server")
	}
	return models[0], nil
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "ai.prompt",
		Name:     "LLM Prompt",
		Category: "Local AI",
		Desc:     "Sends a prompt to a local model and returns its answer.",
		Requires: []registry.Capability{registry.CapOllama},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "prompt", Name: "Prompt", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			modelOption(),
			{ID: "prompt", Name: "Prompt", Kind: registry.OptText, Default: ""},
			{ID: "system", Name: "System Prompt", Kind: registry.OptText, Default: ""},
			{ID: "base", Name: "Server", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "response", Name: "Response", Types: []registry.PortType{registry.TypeText}},
			{ID: "tokens", Name: "Tokens", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ollama.New(rc.Opt("base").String())
			if err != nil {
				return err
			}
			m, err := model(rc)
			if err != nil {
				return err
			}

			prompt := rc.Opt("prompt").String()
			if v, err := rc.In("prompt"); err == nil && v.String() != "" {
				prompt = v.String()
			}
			if strings.TrimSpace(prompt) == "" {
				return fmt.Errorf("no prompt given")
			}

			rc.Log("prompting %s (%d chars)", m, len(prompt))
			resp, err := c.Generate(rc.Ctx(), ollama.GenerateRequest{
				Model:  m,
				Prompt: prompt,
				System: rc.Opt("system").String(),
			})
			if err != nil {
				return err
			}
			rc.Set("response", resp.Response)
			rc.Set("tokens", resp.EvalCount)
			return rc.Next("action")
		},
	})

	// Prompt routing: one model decides which branch handles the input, which
	// is the cheap way to put a small model in front of an expensive one.
	registry.Register(&registry.NodeDef{
		Type:     "ai.route",
		Name:     "Prompt Router",
		Category: "Local AI",
		Desc:     "Asks a model to classify the input, then takes the matching branch.",
		Requires: []registry.Capability{registry.CapOllama},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			modelOption(),
			{ID: "categories", Name: "Categories", Kind: registry.OptText, Default: "question,command,other",
				Desc: "Comma separated. The first three get their own outputs."},
			{ID: "base", Name: "Server", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			action("a", "Category 1", "Runs when the first category matches."),
			action("b", "Category 2", "Runs when the second category matches."),
			action("c", "Category 3", "Runs when the third category matches."),
			action("other", "Unmatched", "Runs when nothing matched."),
			{ID: "category", Name: "Category", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ollama.New(rc.Opt("base").String())
			if err != nil {
				return err
			}
			m, err := model(rc)
			if err != nil {
				return err
			}

			v, err := rc.In("text")
			if err != nil {
				return err
			}
			text := v.String()
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("no text to classify")
			}

			var cats []string
			for _, s := range strings.Split(rc.Opt("categories").String(), ",") {
				if s = strings.TrimSpace(s); s != "" {
					cats = append(cats, s)
				}
			}
			if len(cats) == 0 {
				return fmt.Errorf("no categories configured")
			}

			// The instruction is deliberately blunt about the output format;
			// small models otherwise wrap the answer in an explanation and the
			// match below fails for reasons the user cannot see.
			system := fmt.Sprintf(
				"You classify text. Reply with exactly one of these words and nothing else: %s",
				strings.Join(cats, ", "))

			resp, err := c.Generate(rc.Ctx(), ollama.GenerateRequest{
				Model: m, System: system, Prompt: text,
			})
			if err != nil {
				return err
			}

			answer := strings.ToLower(strings.TrimSpace(resp.Response))
			rc.Set("category", answer)
			rc.Log("routed as %q", answer)

			ports := []string{"a", "b", "c"}
			for i, cat := range cats {
				if i >= len(ports) {
					break
				}
				if strings.Contains(answer, strings.ToLower(cat)) {
					return rc.Next(ports[i])
				}
			}
			return rc.Next("other")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "ai.vision",
		Name:     "Vision",
		Category: "Local AI",
		Desc:     "Asks a vision model about an image file.",
		Requires: []registry.Capability{registry.CapOllama},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "path", Name: "Image Path", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			modelOption(),
			{ID: "path", Name: "Image Path", Kind: registry.OptText, Default: ""},
			{ID: "prompt", Name: "Question", Kind: registry.OptText, Default: "Describe what you see."},
			{ID: "base", Name: "Server", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "response", Name: "Response", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ollama.New(rc.Opt("base").String())
			if err != nil {
				return err
			}
			m, err := model(rc)
			if err != nil {
				return err
			}

			path := rc.Opt("path").String()
			if v, err := rc.In("path"); err == nil && v.String() != "" {
				path = v.String()
			}
			if strings.TrimSpace(path) == "" {
				return fmt.Errorf("no image path given")
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("reading image: %w", err)
			}

			resp, err := c.Generate(rc.Ctx(), ollama.GenerateRequest{
				Model:  m,
				Prompt: rc.Opt("prompt").String(),
				Images: []string{base64.StdEncoding.EncodeToString(raw)},
			})
			if err != nil {
				return err
			}
			rc.Set("response", resp.Response)
			rc.Log("vision: %s", firstLine(resp.Response))
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "ai.embed",
		Name:     "Embedding",
		Category: "Local AI",
		Desc:     "Turns text into an embedding vector.",
		Requires: []registry.Capability{registry.CapOllama},
		Inputs: []registry.Port{
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}, Required: true},
		},
		Options: []registry.Option{
			modelOption(),
			{ID: "base", Name: "Server", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			{ID: "vector", Name: "Vector", Types: []registry.PortType{registry.TypeList}},
			{ID: "dims", Name: "Dimensions", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ollama.New(rc.Opt("base").String())
			if err != nil {
				return err
			}
			m, err := model(rc)
			if err != nil {
				return err
			}
			v, err := rc.In("text")
			if err != nil {
				return err
			}
			vec, err := c.Embed(rc.Ctx(), m, v.String())
			if err != nil {
				return err
			}
			out := make([]any, len(vec))
			for i, f := range vec {
				out[i] = f
			}
			rc.Set("vector", out)
			rc.Set("dims", len(vec))
			return nil
		},
	})

	// Transcription shells out to whisper.cpp or the whisper CLI rather than
	// going through Ollama, which does not serve speech models. The node stays
	// in this pack because it belongs to the same pipeline.
	registry.Register(&registry.NodeDef{
		Type:     "ai.transcribe",
		Name:     "Transcribe Audio",
		Category: "Local AI",
		Desc:     "Runs a local speech-to-text binary over an audio file.",
		// Declared rather than left to the run-time check below: the palette
		// hides what this host cannot run, and without this the transcription
		// node would be the one AI entry showing up on a machine with no
		// speech model installed at all.
		Requires: []registry.Capability{registry.CapWhisper},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "path", Name: "Audio Path", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "path", Name: "Audio Path", Kind: registry.OptText, Default: ""},
			{ID: "binary", Name: "Binary", Kind: registry.OptText, Default: "whisper-cli"},
			{ID: "model", Name: "Model File", Kind: registry.OptText, Default: ""},
			{ID: "language", Name: "Language", Kind: registry.OptText, Default: "auto"},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "text", Name: "Transcript", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			bin := rc.Opt("binary").String()
			if !hostexec.Available(bin) {
				return fmt.Errorf("%s is not installed on this host", bin)
			}

			path := rc.Opt("path").String()
			if v, err := rc.In("path"); err == nil && v.String() != "" {
				path = v.String()
			}
			if strings.TrimSpace(path) == "" {
				return fmt.Errorf("no audio path given")
			}

			args := []string{"-f", path, "--no-timestamps"}
			if mf := rc.Opt("model").String(); mf != "" {
				args = append(args, "-m", mf)
			}
			if lang := rc.Opt("language").String(); lang != "" && lang != "auto" {
				args = append(args, "-l", lang)
			}

			out, err := hostexec.Run(rc.Ctx(), bin, args...)
			if err != nil {
				return err
			}
			text := strings.TrimSpace(out)
			rc.Set("text", text)
			rc.Log("transcribed %d chars", len(text))
			return rc.Next("action")
		},
	})
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
