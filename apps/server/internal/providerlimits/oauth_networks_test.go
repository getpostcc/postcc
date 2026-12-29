package providerlimits

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDribbbleScalesPicturesUpToTwentyMegapixels(t *testing.T) {
	t.Parallel()
	require.Empty(t, DribbblePictureProblem("image/jpeg", 5160, 3870))
	require.Contains(t, DribbblePictureProblem("image/jpeg", 5200, 3900), "too large to scale down")
	require.Empty(t, DribbblePictureProblem("image/png", 800, 600))
}
