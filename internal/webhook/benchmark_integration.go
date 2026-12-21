//go:build integration

package webhook

// BenchmarkSignature uses the production signing primitive without opening a socket.
func BenchmarkSignature(secret []byte, id string, unix int64, body []byte) string {
	return signature(secret, id, unix, body)
}
