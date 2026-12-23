package themes

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltInTonesComposeUnderTheColour(t *testing.T) {
	own := BuiltIns()["dither-orange"]
	slate, ok := BuiltIns()["dither-orange-slate"]
	require.True(t, ok)
	require.Equal(t, "Dithered · Orange · Slate", slate.Name)
	for _, scheme := range []ColorScheme{SchemeLight, SchemeDark} {
		require.NotEqual(t, own.Schemes.For(scheme).Colors.Canvas, slate.Schemes.For(scheme).Colors.Canvas, scheme)
		require.Equal(t, own.Schemes.For(scheme).Colors.ActionFocal, slate.Schemes.For(scheme).Colors.ActionFocal, scheme)
		require.Equal(t, own.Schemes.For(scheme).Components, slate.Schemes.For(scheme).Components, scheme)
	}

	// A style's own tone keeps the plain id, and an untinted style has no tones.
	_, ok = BuiltIns()["flat-orange-slate"]
	require.False(t, ok)
	_, ok = BuiltIns()["sharp-orange-warm"]
	require.False(t, ok)

	service := &Service{}
	require.NoError(t, service.validateReference(t.Context(), nil, "org-1", builtInReference(slate)))
	require.ErrorIs(t, service.validateReference(t.Context(), nil, "org-1", ThemeReference{Kind: ReferenceBuiltIn, ID: "dither-orange-sepia", Version: 1}), ErrInvalidInput)
}

// Crisp asks for accent actions: its primary buttons wear whichever colour the
// theme is in, also under another tone. Other styles keep their ink buttons.
func TestBuiltInAccentActionsFollowTheColour(t *testing.T) {
	for _, id := range []string{"crisp-cobalt", "crisp-green", "crisp-cobalt-warm"} {
		family, ok := BuiltIns()[id]
		require.True(t, ok, id)
		for _, scheme := range []ColorScheme{SchemeLight, SchemeDark} {
			colors := family.Schemes.For(scheme).Colors
			require.Equal(t, colors.ActionFocal, colors.ActionPrimary, "%s %s", id, scheme)
			require.Equal(t, colors.ActionFocalInk, colors.ActionPrimaryInk, "%s %s", id, scheme)
			require.Equal(t, colors.ActionFocalHover, colors.ActionPrimaryHover, "%s %s", id, scheme)
			require.Equal(t, colors.ActionFocalActive, colors.ActionPrimaryActive, "%s %s", id, scheme)
		}
	}
	fresh := BuiltIns()["fresh-cobalt"].Schemes.For(SchemeLight).Colors
	require.NotEqual(t, fresh.ActionFocal, fresh.ActionPrimary)
}
