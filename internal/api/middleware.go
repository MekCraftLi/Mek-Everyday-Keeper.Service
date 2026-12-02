package api

import (
	"compress/gzip"
	"crypto/subtle"
	"io"
	"net/http"
	"strings"
)

// AuthMiddleware enforces static Bearer Token authentication using constant-time comparison.
func AuthMiddleware(expectedToken string, next http.Handler) http.Handler {
	expected := []byte(expectedToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(auth, prefix) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		provided := []byte(strings.TrimSpace(auth[len(prefix):]))
		if len(provided) != len(expected) || subtle.ConstantTimeCompare(provided, expected) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// BodyLimitAndGzipMiddleware enforces max raw request size and transparently decodes gzip bodies
// with decompressed size limiting (zip-bomb protection).
func BodyLimitAndGzipMiddleware(maxBytes int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
				gz, err := gzip.NewReader(r.Body)
				if err != nil {
					writeError(w, http.StatusBadRequest, "invalid_gzip", "failed to decode gzip request body")
					return
				}
				// Limit decompressed stream as well to defend against gzip bombs.
				r.Body = &limitedReadCloser{
					Reader: io.LimitReader(gz, maxBytes+1),
					closers: []io.Closer{
						gz,
						r.Body,
					},
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type limitedReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (l *limitedReadCloser) Close() error {
	var firstErr error
	for _, c := range l.closers {
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
