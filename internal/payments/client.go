package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// Doer sends HTTP requests (an *http.Client).
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Call sends a request to a provider's API and decodes a JSON answer into
// out. Any status outside 2xx is ErrProvider; the provider's answer goes
// to the log (it can name the problem) but not to the person.
func Call(ctx context.Context, d Doer, method, url string, header http.Header, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	res, err := d.Do(req)
	if err != nil {
		return fmt.Errorf("payment provider unreachable: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		slog.Warn("payment provider error", "host", req.URL.Host, "status", res.StatusCode, "body", truncate(data, 500))
		return ErrProvider
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// JSONBody encodes v for Call.
func JSONBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}
