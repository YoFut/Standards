//go:build ignore

package service

import (
	"context"
	"net/http"
	"time"
)

type customClient struct{}

type customResponse struct{}

func (customClient) Do(_ any) (customResponse, error) { return customResponse{}, nil }

func callCustom(c customClient) {
	_, _ = c.Do(nil)
}

func fetchClosed(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}