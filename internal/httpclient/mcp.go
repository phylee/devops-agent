package httpclient

import (
	"net/http"
)

func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
