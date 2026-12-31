package model

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"devops-agent/internal/httpclient"
)

func validateModelEndpoint(endpoint string) error {
	if err := httpclient.ValidateEndpoint(endpoint); err != nil {
		return err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return err
	}
	if strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/v1") {
		return errors.New("Endpoint URL 请填写基础地址，去掉末尾的 /v1")
	}
	return nil
}

func modelAPIURL(endpoint, path string) string {
	return strings.TrimRight(endpoint, "/") + "/v1" + path
}

func protocolName(p string) string {
	if p == "" {
		return "openai"
	}
	return p
}

func validateProtocol(p string) error {
	switch protocolName(p) {
	case "openai", "openai-responses", "anthropic":
		return nil
	default:
		return errors.New("不支持的模型协议")
	}
}

func modelHeaders(protocol, token string) http.Header {
	h := http.Header{}
	if protocol == "anthropic" {
		h.Set("anthropic-version", "2023-06-01")
		if token != "" {
			h.Set("x-api-key", token)
		}
	} else if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}
