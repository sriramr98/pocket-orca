package aws

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/aws/aws-lambda-go/events"
)

// NewLambdaHandler adapts an http.Handler for AWS Lambda Function URL events.
func NewLambdaHandler(h http.Handler) func(context.Context, events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	return func(ctx context.Context, event events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
		method := strings.TrimSpace(event.RequestContext.HTTP.Method)
		if method == "" {
			method = http.MethodGet
		}

		path := event.RawPath
		if path == "" {
			path = event.RequestContext.HTTP.Path
		}
		if path == "" {
			path = "/"
		}
		targetURL := path
		if event.RawQueryString != "" {
			targetURL += "?" + event.RawQueryString
		}

		var bodyBytes []byte
		if event.IsBase64Encoded {
			decoded, err := base64.StdEncoding.DecodeString(event.Body)
			if err != nil {
				return events.LambdaFunctionURLResponse{
					StatusCode: http.StatusBadRequest,
					Headers:    map[string]string{"Content-Type": "application/json"},
					Body:       `{"error":"invalid base64 request body"}`,
				}, nil
			}
			bodyBytes = decoded
		} else {
			bodyBytes = []byte(event.Body)
		}

		req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return events.LambdaFunctionURLResponse{
				StatusCode: http.StatusBadRequest,
				Headers:    map[string]string{"Content-Type": "application/json"},
				Body:       `{"error":"invalid request"}`,
			}, nil
		}

		for k, v := range event.Headers {
			req.Header.Set(k, v)
			if strings.EqualFold(k, "host") {
				req.Host = v
			}
		}

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		res := rec.Result()
		defer res.Body.Close()

		headers := make(map[string]string, len(res.Header))
		for k, vals := range res.Header {
			if len(vals) == 0 || strings.EqualFold(k, "set-cookie") {
				continue
			}
			headers[k] = strings.Join(vals, ", ")
		}

		var cookies []string
		for _, cookie := range res.Cookies() {
			cookies = append(cookies, cookie.String())
		}

		return events.LambdaFunctionURLResponse{
			StatusCode: res.StatusCode,
			Headers:    headers,
			Body:       rec.Body.String(),
			Cookies:    cookies,
		}, nil
	}
}
