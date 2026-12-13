// Package logredact removes credentials from log lines before they are
// shown in the admin page or downloaded, and -- through Writer -- before
// the backend writes them to the journal at all.
package logredact

import (
	"bytes"
	"io"
	"regexp"
	"sync"
)

// keyValue catches key=value, key: value and "key":"value" forms; the value
// is replaced, the key kept ("token expired" stays readable).
var keyValue = regexp.MustCompile(`(?i)\b(password|passwd|passphrase|psk|token|access_token|refresh_token|secret|client_secret|api[_-]?key|authorization)("?\s*[:=]\s*"?)((?:bearer\s+)?)([^\s"',;&}]+)`)

var bearer = regexp.MustCompile(`(?i)\b(bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)

// signedQuery catches the query parameters of signed/temporary content URLs
// (CDN signatures, AWS/GCS presigned URLs, OAuth codes): the URL stays
// readable for debugging, the part that grants access does not.
var signedQuery = regexp.MustCompile(`(?i)([?&](?:signature|sig|policy|key-pair-id|x-amz-signature|x-amz-credential|x-amz-security-token|x-goog-signature|x-goog-credential|hdnts|__gda__|code|api_key|apikey|auth)=)[^&\s"'#]+`)

// Line returns line with credential values replaced by ***.
func Line(line string) string {
	line = signedQuery.ReplaceAllString(line, "${1}***")
	line = keyValue.ReplaceAllString(line, "${1}${2}${3}***")
	return bearer.ReplaceAllString(line, "${1}***")
}

// Writer redacts complete lines on their way to w. The backend installs it
// as the standard logger's output, so no log.Printf anywhere can put a
// token or signed URL into the journal.
type Writer struct {
	mu      sync.Mutex
	w       io.Writer
	pending []byte
}

// NewWriter returns a Writer that redacts every line written to w.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

func (r *Writer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = append(r.pending, p...)
	for {
		i := bytes.IndexByte(r.pending, '\n')
		if i < 0 {
			break
		}
		if _, err := io.WriteString(r.w, Line(string(r.pending[:i]))+"\n"); err != nil {
			r.pending = r.pending[i+1:]
			return len(p), err
		}
		r.pending = r.pending[i+1:]
	}
	if len(r.pending) > 64*1024 {
		_, _ = io.WriteString(r.w, Line(string(r.pending))+"\n")
		r.pending = r.pending[:0]
	}
	return len(p), nil
}
