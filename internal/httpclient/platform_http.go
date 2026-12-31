package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

func RequestWithToken(ctx context.Context, method, endpoint, secret string, input, output any) error {
	return RequestWithClient(ctx, &http.Client{Timeout: 25 * time.Second, CheckRedirect: NoRedirect}, method, endpoint, secret, input, output)
}
func RequestWithClient(ctx context.Context, client *http.Client, method, endpoint, secret string, input, output any) error {
	headers := http.Header{}
	if secret != "" {
		headers.Set("Authorization", "Bearer "+secret)
	}
	return RequestWithHeaders(ctx, client, method, endpoint, headers, input, output)
}
func RequestWithHeaders(ctx context.Context, client *http.Client, method, endpoint string, headers http.Header, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	r.Header = headers.Clone()
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%s %s 返回 HTTP %d", method, r.URL.Path, res.StatusCode)
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(output)
}
