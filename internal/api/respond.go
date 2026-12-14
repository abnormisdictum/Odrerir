package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// maxBody caps every request body. The API only takes small JSON objects.
const maxBody = 64 << 10

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fail sends an error message that is safe to show. Details stay in the log.
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// userError is a problem the person can fix; its text is shown to them.
type userError string

func (e userError) Error() string { return string(e) }

// failErr sends a userError as 400 and anything else as 500.
func failErr(w http.ResponseWriter, r *http.Request, err error) {
	var ue userError
	if errors.As(err, &ue) {
		fail(w, http.StatusBadRequest, string(ue))
		return
	}
	internal(w, r, err)
}

// internal logs an unexpected error and sends a generic 500.
func internal(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "path", r.URL.Path, "err", err)
	fail(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
}

// decode reads exactly one JSON object with only known fields.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeMax(w, r, dst, maxBody)
}

// decodeMax is decode with another size limit (for uploaded backups).
func decodeMax(w http.ResponseWriter, r *http.Request, dst any, max int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, http.StatusUnsupportedMediaType, "Expected JSON.")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		fail(w, http.StatusBadRequest, "The request was not valid.")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "The request was not valid.")
		return false
	}
	return true
}
