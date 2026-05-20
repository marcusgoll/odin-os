package comments

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMentions(t *testing.T) {
	require.Equal(t, []string{"marcus"}, ParseMentions("Hey @marcus, check this"))
	require.Equal(t, []string{"a", "b"}, ParseMentions("@a and @b"))
	require.Empty(t, ParseMentions("no mentions here"))
	require.Empty(t, ParseMentions("`@code` is not a mention"))
	require.Empty(t, ParseMentions("```\n@fence\n```"))
	require.Equal(t, []string{"real"}, ParseMentions("```\n@fence\n``` but @real is"))
	require.Equal(t, []string{"self"}, ParseMentions("@self @self")) // dedup
}
