package postgeneration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/openpost/backend/internal/ai"
)

const translateSystemPrompt = `You translate social post copy into one target language for the author to publish.
Write the way a native creator on social media would: natural and idiomatic, never word for word.
Keep the author's meaning, tone and level of formality. Add nothing and leave nothing out.
Keep line breaks, emoji, URLs, @mentions and numbers exactly as written. Keep #hashtags as hashtags: translate a hashtag only when the translated tag is one people in that language really use, otherwise leave it as written.
Leave brand, product and personal names untranslated.
A field with max_characters must fit that many characters; tighten the wording rather than exceed it.
Text already in the target language comes back unchanged.
Never use em dashes or en dashes. Return every field under its key and only data that matches the supplied JSON Schema.`

// TranslationLanguages are the languages copy can be translated into, by
// BCP 47 tag, with the name the model is given. Every language a destination
// offers for its other-language versions (localizedcopy.Languages) is here,
// so a version can always be filled by translation.
var TranslationLanguages = map[string]string{
	"en":      "English",
	"en-GB":   "British English",
	"zh-Hans": "Simplified Chinese",
	"zh-Hant": "Traditional Chinese",
	"ja":      "Japanese",
	"ko":      "Korean",
	"es":      "Spanish",
	"es-419":  "Latin American Spanish",
	"pt":      "Portuguese",
	"pt-BR":   "Brazilian Portuguese",
	"pt-PT":   "European Portuguese",
	"fr":      "French",
	"de":      "German",
	"it":      "Italian",
	"ru":      "Russian",
	"ar":      "Arabic",
	"hi":      "Hindi",
	"id":      "Indonesian",
	"th":      "Thai",
	"vi":      "Vietnamese",
	"tr":      "Turkish",
	"ms":      "Malay",
	"fil":     "Filipino",
	"nl":      "Dutch",
	"pl":      "Polish",
	"uk":      "Ukrainian",
	"sv":      "Swedish",
}

const maxTranslationFields = 8

// TranslationField is one piece of copy to translate, named by the caller.
type TranslationField struct {
	Key  string `json:"key" doc:"Caller's name for the field, returned with its translation" minLength:"1" maxLength:"100"`
	Text string `json:"text" doc:"Copy to translate" maxLength:"12000"`
	// MaxCharacters is the length the translation must fit; zero means no limit.
	MaxCharacters int `json:"max_characters,omitempty" doc:"Characters the translation must fit; omit when there is no limit" minimum:"0" maximum:"100000"`
}

type TranslateInput struct {
	Language string
	Fields   []TranslationField
}

// TranslatedField is one field's translation.
type TranslatedField struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

type TranslateResult struct {
	Fields []TranslatedField `json:"fields"`
	Model  string            `json:"model"`
}

type translatePrompt struct {
	TargetLanguage string             `json:"target_language"`
	Fields         []TranslationField `json:"fields"`
}

// Translate puts every field into the target language in one request, so a
// title and its description stay consistent. Fields come back in the order
// given. A field with nothing in it is returned as it is and not sent.
func (s *Service) Translate(ctx context.Context, input TranslateInput) (TranslateResult, error) {
	language, known := TranslationLanguages[input.Language]
	if !known {
		return TranslateResult{}, ErrInvalidInput
	}
	send, err := translatableFields(input.Fields)
	if err != nil {
		return TranslateResult{}, err
	}

	prompt, err := json.Marshal(translatePrompt{TargetLanguage: language, Fields: send})
	if err != nil {
		return TranslateResult{}, fmt.Errorf("marshal translate prompt: %w", err)
	}
	generationContext, cancel := context.WithTimeout(ctx, generationTimeout)
	defer cancel()
	generated, err := s.generator.Generate(generationContext, ai.GenerateRequest{
		Model:           s.model,
		SystemPrompt:    translateSystemPrompt,
		UserPrompt:      string(prompt),
		ResponseSchema:  translateResponseSchema(),
		MaxOutputTokens: maxOutputTokens,
		ReasoningEffort: ai.ReasoningEffortLow,
	})
	if err != nil {
		return TranslateResult{}, err
	}
	var parsed struct {
		Fields []TranslatedField `json:"fields"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(generated.Text)), &parsed); err != nil {
		return TranslateResult{}, ErrInvalidResponse
	}
	translated := make(map[string]string, len(parsed.Fields))
	for _, field := range parsed.Fields {
		translated[field.Key] = normalizeWritingPunctuation(field.Text)
	}

	result := TranslateResult{Model: s.model}
	if model := strings.TrimSpace(generated.Model); model != "" {
		result.Model = model
	}
	result.Fields, err = translatedInOrder(input.Fields, translated)
	if err != nil {
		return TranslateResult{}, err
	}
	return result, nil
}

// translatableFields checks the request and returns the fields that have
// something to translate, with their keys trimmed.
func translatableFields(fields []TranslationField) ([]TranslationField, error) {
	if len(fields) == 0 || len(fields) > maxTranslationFields {
		return nil, ErrInvalidInput
	}
	seen := make(map[string]bool, len(fields))
	var send []TranslationField
	for _, field := range fields {
		key := strings.TrimSpace(field.Key)
		if key == "" || seen[key] || field.MaxCharacters < 0 || len(field.Text) > maxGeneratedLength {
			return nil, ErrInvalidInput
		}
		seen[key] = true
		if strings.TrimSpace(field.Text) != "" {
			send = append(send, TranslationField{Key: key, Text: field.Text, MaxCharacters: field.MaxCharacters})
		}
	}
	if len(send) == 0 {
		return nil, ErrInvalidInput
	}
	return send, nil
}

// translatedInOrder returns one field per requested field, in the order asked
// for. A field that was empty comes back as it was.
func translatedInOrder(fields []TranslationField, translated map[string]string) ([]TranslatedField, error) {
	result := make([]TranslatedField, 0, len(fields))
	for _, field := range fields {
		key := strings.TrimSpace(field.Key)
		if strings.TrimSpace(field.Text) == "" {
			result = append(result, TranslatedField{Key: key, Text: field.Text})
			continue
		}
		text := translated[key]
		// A missing field, or one over its limit, is a reply the author cannot use.
		if text == "" || len(text) > maxGeneratedLength ||
			(field.MaxCharacters > 0 && utf8.RuneCountInString(text) > field.MaxCharacters) {
			return nil, ErrInvalidResponse
		}
		result = append(result, TranslatedField{Key: key, Text: text})
	}
	return result, nil
}

func translateResponseSchema() *ai.JSONSchema {
	return &ai.JSONSchema{
		Name:        "openpost_post_translation",
		Description: "The translated fields",
		Schema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"fields"},
			"properties": map[string]any{
				"fields": map[string]any{
					"type":     "array",
					"minItems": 1,
					"maxItems": maxTranslationFields,
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": false,
						"required":             []string{"key", "text"},
						"properties": map[string]any{
							"key":  map[string]any{"type": "string"},
							"text": map[string]any{"type": "string", "minLength": 1, "maxLength": maxGeneratedLength},
						},
					},
				},
			},
		},
	}
}
