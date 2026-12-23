package postgeneration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/openpost/backend/internal/localizedcopy"
	"github.com/stretchr/testify/require"
)

// A destination's other-language version is filled by translating the main
// copy, so every language a destination offers has to be one that translates.
func TestEveryLanguageADestinationOffersCanBeTranslatedInto(t *testing.T) {
	offered := localizedcopy.Languages()
	require.NotEmpty(t, offered)
	for _, tag := range offered {
		require.NotEmpty(t, TranslationLanguages[tag], "no translation name for %s", tag)
	}
}

func TestTranslateSendsEveryFilledFieldOnceAndKeepsTheOrder(t *testing.T) {
	service, generator := newShortenService(t,
		`{"fields":[{"key":"text","text":"Harbour at dawn. #travel"},{"key":"title","text":"Lisbon in one minute"}]}`,
	)

	result, err := service.Translate(context.Background(), TranslateInput{
		Language: "en",
		Fields: []TranslationField{
			{Key: "title", Text: "一分钟看里斯本", MaxCharacters: 100},
			{Key: "empty", Text: "  "},
			{Key: "text", Text: "清晨的港口。#travel"},
		},
	})

	require.NoError(t, err)
	require.Equal(t, []TranslatedField{
		{Key: "title", Text: "Lisbon in one minute"},
		{Key: "empty", Text: "  "},
		{Key: "text", Text: "Harbour at dawn. #travel"},
	}, result.Fields)
	require.Equal(t, "test-model", result.Model)

	require.Len(t, generator.prompts, 1)
	var sent translatePrompt
	require.NoError(t, json.Unmarshal([]byte(generator.prompts[0]), &sent))
	require.Equal(t, "English", sent.TargetLanguage)
	require.Equal(t, []TranslationField{
		{Key: "title", Text: "一分钟看里斯本", MaxCharacters: 100},
		{Key: "text", Text: "清晨的港口。#travel"},
	}, sent.Fields)
}

func TestTranslateRefusesAReplyTheAuthorCannotUse(t *testing.T) {
	cases := map[string]string{
		"a field is missing":        `{"fields":[{"key":"title","text":"Lisbon"}]}`,
		"a field is over its limit": `{"fields":[{"key":"title","text":"Lisbon in one long minute"},{"key":"text","text":"Harbour"}]}`,
		"the reply is not the data": `Sure! Here is your translation.`,
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			service, _ := newShortenService(t, reply)
			_, err := service.Translate(context.Background(), TranslateInput{
				Language: "en",
				Fields: []TranslationField{
					{Key: "title", Text: "一分钟看里斯本", MaxCharacters: 10},
					{Key: "text", Text: "清晨的港口"},
				},
			})
			require.ErrorIs(t, err, ErrInvalidResponse)
		})
	}
}

func TestTranslateRejectsInputBeforeCallingTheModel(t *testing.T) {
	cases := map[string]TranslateInput{
		"an unknown language":  {Language: "tlh", Fields: []TranslationField{{Key: "text", Text: "Hello"}}},
		"no fields":            {Language: "en"},
		"nothing to translate": {Language: "en", Fields: []TranslationField{{Key: "text", Text: " "}}},
		"a repeated key":       {Language: "en", Fields: []TranslationField{{Key: "text", Text: "a"}, {Key: "text", Text: "b"}}},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			service, generator := newShortenService(t)
			_, err := service.Translate(context.Background(), input)
			require.ErrorIs(t, err, ErrInvalidInput)
			require.Empty(t, generator.prompts)
		})
	}
}
