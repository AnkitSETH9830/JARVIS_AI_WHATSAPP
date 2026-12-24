package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"whatsapp-bot/pkg/udl"
)

func writeUDLJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func handleUDLPlatformsAPI(w http.ResponseWriter, r *http.Request) {
	writeUDLJSON(w, http.StatusOK, map[string]interface{}{
		"success":   true,
		"engine":    "local-native",
		"platforms": udl.Catalog(),
	})
}

func handleUDLInfoAPI(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("url"))
	if target == "" {
		writeUDLJSON(w, http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "missing url query parameter",
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	info, err := udl.ResolveLocal(ctx, target)
	if err != nil {
		writeUDLJSON(w, http.StatusBadGateway, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	writeUDLJSON(w, http.StatusOK, info)
}
