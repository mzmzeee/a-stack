package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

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

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// quotePath is shellQuote for a path with forward slashes. On Windows,
// Claude Code runs hook commands in Git Bash, which mangles backslashes;
// a-stack reads C:/folder as C:\folder.
func quotePath(path string) string { return shellQuote(filepath.ToSlash(path)) }

func writeAtomic(file string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(mode)
	}

	if err == nil {
		err = tmp.Sync()
	}

	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return err
	}

	return stack.Rename(tmp.Name(), file)
}
