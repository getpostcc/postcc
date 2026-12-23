package productbrand

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSourceLinkPointsAtTheRunningVersion(t *testing.T) {
	t.Parallel()

	const commit = "0123456789abcdef0123456789abcdef01234567"
	const tagged = "https://code.example/postcc/tree/src-{commit}"
	require.Equal(t, "https://code.example/postcc/tree/src-0123456789ab", SourceLink(tagged, commit))
	require.Equal(t, "https://code.example/postcc/tree/src-0123456789ab", SourceLink(tagged, commit+"-dirty"))
	require.Equal(t, "https://code.example/postcc", SourceLink(" https://code.example/postcc ", "unknown"))
}

func TestSourceLinkIsLeftOutWhenItCannotBeRight(t *testing.T) {
	t.Parallel()

	require.Empty(t, SourceLink("", "0123456789ab"))
	require.Empty(t, SourceLink("javascript:alert(1)", "0123456789ab"))
	require.Empty(t, SourceLink("https://code.example/tree/{commit}", "unknown"))
	require.Empty(t, SourceLink("https://code.example/tree/{commit}", "-dirty"))
}
