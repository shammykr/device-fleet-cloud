// Package api exposes the REST endpoints and the device WebSocket route.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/shammykr/device-fleet-cloud/internal/events"
	"github.com/shammykr/device-fleet-cloud/internal/gateway"
	"github.com/shammykr/device-fleet-cloud/internal/settings"
	"github.com/shammykr/device-fleet-cloud/internal/snapshots"
)

const (
	maxSettingsBytes = 16 << 10
	maxSnapshotBytes = 5 << 20
	defaultEvents    = 50
	maxEvents        = 200
)

var validDeviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type API struct {
	Settings  *settings.Store
	Gateway   *gateway.Gateway
	Snapshots *snapshots.Uploader
	Events    *events.Store
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("PUT /devices/{id}/settings", withDevice(a.putSettings))
	mux.HandleFunc("GET /devices/{id}/settings", withDevice(a.getSettings))
	mux.HandleFunc("POST /devices/{id}/snapshots", withDevice(a.postSnapshot))
	mux.HandleFunc("GET /devices/{id}/events", withDevice(a.listEvents))
	mux.HandleFunc("GET /devices/{id}/ws", withDevice(a.Gateway.Handle))
	return mux
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request, deviceID string) {
	var desired map[string]any
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettingsBytes)).Decode(&desired)
	if err != nil || desired == nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object of at most 16 KiB")
		return
	}
	rec, err := a.Settings.Put(r.Context(), deviceID, desired)
	if err != nil {
		internalError(w, err)
		return
	}
	// The settings are saved, so a failed push is not a failed request: the
	// device still receives them the next time it connects.
	routed, err := a.Gateway.Notify(r.Context(), rec)
	if err != nil {
		slog.Error("push not routed", "device", deviceID, "err", err)
	}
	slog.Info("settings updated", "device", deviceID, "version", rec.Version, "routed", routed)
	writeJSON(w, http.StatusOK, rec)
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request, deviceID string) {
	rec, err := a.Settings.Get(r.Context(), deviceID)
	if errors.Is(err, settings.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (a *API) postSnapshot(w http.ResponseWriter, r *http.Request, deviceID string) {
	image, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSnapshotBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "snapshot must be at most 5 MiB")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read body")
		return
	}
	contentType := http.DetectContentType(image)
	if contentType != "image/jpeg" && contentType != "image/png" {
		writeError(w, http.StatusUnsupportedMediaType, "snapshot must be a JPEG or PNG image")
		return
	}
	job, err := a.Snapshots.Upload(r.Context(), deviceID, contentType, image)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"snapshot_id": job.SnapshotID})
}

func (a *API) listEvents(w http.ResponseWriter, r *http.Request, deviceID string) {
	limit := defaultEvents
	if q := r.URL.Query().Get("limit"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > maxEvents {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	list, err := a.Events.List(r.Context(), deviceID, limit)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": list})
}

func withDevice(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validDeviceID.MatchString(id) {
			writeError(w, http.StatusBadRequest, "invalid device id")
			return
		}
		h(w, r, id)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}
