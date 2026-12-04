package codebuddy

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatRequestGzipped(t *testing.T) {
	require.True(t, ChatRequestGzipped(ProfileCNCLI, 1))
	require.True(t, ChatRequestGzipped(ProfileIntlCLI, 1))
	require.True(t, ChatRequestGzipped(ProfileIntlWork, 1))
	require.False(t, ChatRequestGzipped(ProfileCNWork, 1023))
	require.True(t, ChatRequestGzipped(ProfileCNWork, 1024))
	require.False(t, ChatRequestGzipped("", 1<<20), "an unknown profile keeps identity")
}

func TestEncodeChatRequestBodyRoundTrips(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"` + strings.Repeat("hello ", 4096) + `"}],"model":"glm-5.2"}`)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ { // pooled writers must not share state
		wg.Add(1)
		go func() {
			defer wg.Done()
			encoded, encoding := EncodeChatRequestBody(body, ProfileCNCLI)
			require.Equal(t, "gzip", encoding)
			require.Less(t, len(encoded), len(body)/10)
			zr, err := gzip.NewReader(bytes.NewReader(encoded))
			require.NoError(t, err)
			decoded, err := io.ReadAll(zr)
			require.NoError(t, err)
			require.Equal(t, string(body), string(decoded))
		}()
	}
	wg.Wait()

	encoded, encoding := EncodeChatRequestBody(body[:100], ProfileCNWork)
	require.Empty(t, encoding)
	require.Equal(t, string(body[:100]), string(encoded))
	require.Equal(t, map[string]string{"Accept-Encoding": "identity"}, ChatTransferHeaders(""))
	require.Equal(t, map[string]string{"Accept-Encoding": "identity", "Content-Encoding": "gzip"}, ChatTransferHeaders("gzip"))
}
