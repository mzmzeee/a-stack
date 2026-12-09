package main

import (
	"context"
	"encoding/json"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// sessionPages reads every page of one session page kind, at one read
// revision, and calls each for every item.
func sessionPages[T any](ctx context.Context, client *stack.Client, request stack.SnapshotPageRequest, each func(T)) error {
	request.Limit = 100
	for {
		data, err := client.Do(ctx, "POST", "/v1/session/page", request)
		if err != nil {
			return err
		}

		var page struct {
			Data struct {
				ReadRevision int64  `json:"read_revision"`
				Items        []T    `json:"items"`
				Next         string `json:"next"`
			} `json:"data"`
		}
		if json.Unmarshal(data, &page) != nil {
			return invalid("invalid service response")
		}

		for _, item := range page.Data.Items {
			each(item)
		}

		if page.Data.Next == "" {
			return nil
		}

		request.After, request.ReadRevision = page.Data.Next, page.Data.ReadRevision
	}
}
