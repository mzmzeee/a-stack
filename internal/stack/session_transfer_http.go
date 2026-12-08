package stack

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

const MaxTransferBytes = 64 << 20

func apiSizeLimit(path string) int {
	if path == "/v1/relay/claim" || path == "/v1/relay/begin" || path == "/v1/relay/result" {
		return 8192
	}

	if path == "/v1/session/transfer/export" || path == "/v1/session/transfer/import" {
		return MaxTransferBytes
	}

	return MaxRequestBytes
}

// slowRequestTimeout bounds a transfer of up to MaxTransferBytes over a slow
// tailnet relay, or the backup of a large database. Every other request keeps
// the usual client and server limits.
const slowRequestTimeout = 5 * time.Minute

func slowRequest(path string) bool {
	return path == "/v1/session/transfer/export" || path == "/v1/session/transfer/import" || path == "/v1/storage/backup"
}

// allowSlowRequest lifts the server's read and write limits for one request
// that has passed authentication.
func allowSlowRequest(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(slowRequestTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

func transferJSON(w http.ResponseWriter, r *http.Request, target any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return failure("invalid_input", "Content-Type application/json required")
	}

	limit := MaxRequestBytes
	if r.URL.Path == "/v1/session/transfer/import" {
		limit = MaxTransferBytes
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(limit)))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()

	if err = decoder.Decode(target); err != nil {
		return failure("invalid_input", "invalid or oversized transfer JSON")
	}

	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return failure("invalid_input", "exactly one JSON value required")
	}

	return nil
}

func (s *Service) transferHTTP(w http.ResponseWriter, r *http.Request, token string) bool {
	if r.URL.Path != "/v1/connect/code" && r.URL.Path != "/v1/session/invite" && r.URL.Path != "/v1/session/link" && r.URL.Path != "/v1/session/links" && !strings.HasPrefix(r.URL.Path, "/v1/session/transfer/") {
		return false
	}

	if r.Method != http.MethodPost {
		writeError(w, failure("invalid_input", "POST required"))
		return true
	}

	if r.URL.Path == "/v1/session/transfer/import" || r.URL.Path == "/v1/session/transfer/export" {
		p, err := authenticate(r.Context(), s.Store.db, token)
		if err == nil {
			err = operator(p)
		}

		if err != nil {
			writeError(w, err)
			return true
		}

		if !s.transferBusy.CompareAndSwap(false, true) {
			writeError(w, &Error{Code: "rate_limited", Message: "another Session transfer is in progress; retry later", Retryable: true, RetryAfter: 1})
			return true
		}

		defer s.transferBusy.Store(false)
		allowSlowRequest(w)
	}

	var data any
	var err error
	switch r.URL.Path {
	case "/v1/connect/code":
		var request struct {
			CodeHash string `json:"code_hash"`
		}
		if err = requestJSON(w, r, &request); err == nil {
			err = s.Store.CreateOwnerCode(r.Context(), token, request.CodeHash)
		}
	case "/v1/session/links":
		var request struct{}
		if err = requestJSON(w, r, &request); err == nil {
			data, err = s.Store.ListSessionLinks(r.Context(), token)
		}
	case "/v1/session/link":
		var request SessionLinkRequest
		if err = requestJSON(w, r, &request); err == nil {
			data, err = s.Store.WriteSessionLink(r.Context(), token, request)
		}
	case "/v1/session/invite":
		var request SessionInviteRequest
		if err = requestJSON(w, r, &request); err == nil {
			data, err = s.Store.InviteSession(r.Context(), token, request)
		}
	case "/v1/session/transfer/export":
		var request TransferExportRequest
		if err = transferJSON(w, r, &request); err == nil {
			data, err = s.Store.ExportTransfer(r.Context(), token, request)
		}
	case "/v1/session/transfer/import":
		var request TransferImportRequest
		if err = transferJSON(w, r, &request); err == nil {
			data, err = s.Store.ImportTransfer(r.Context(), token, request)
		}
	case "/v1/session/transfer/status", "/v1/session/transfer/seal", "/v1/session/transfer/activate", "/v1/session/transfer/recover":
		var request TransferChangeRequest
		if err = requestJSON(w, r, &request); err == nil {
			data, err = s.Store.ChangeTransfer(r.Context(), token, strings.TrimPrefix(r.URL.Path, "/v1/session/transfer/"), request)
		}
	default:
		err = failure("not_found", "unknown transfer endpoint")
	}

	if err != nil {
		writeError(w, err)
	} else {
		writeJSON(w, http.StatusOK, map[string]any{"data": data})
	}

	return true
}
