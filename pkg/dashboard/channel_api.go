package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"whatsapp-bot/pkg/commands"
	"whatsapp-bot/pkg/whatsapp"
)

func handleChannelFollowAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeUDLJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "POST required"})
		return
	}
	if whatsapp.GlobalWA == nil || whatsapp.GlobalWA.Client == nil || !whatsapp.GlobalWA.Client.IsConnected() {
		writeUDLJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"success": false, "error": "WhatsApp client not connected"})
		return
	}
	var body struct {
		Invite string `json:"invite"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeUDLJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "invalid JSON body"})
		return
	}
	key := commands.ExtractChannelInviteCode(body.Invite)
	if key == "" {
		writeUDLJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "invalid channel invite link/code"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	info, err := whatsapp.GlobalWA.Client.GetNewsletterInfoWithInvite(ctx, key)
	if err != nil {
		writeUDLJSON(w, http.StatusBadGateway, map[string]interface{}{
			"success": false,
			"stage":   "info",
			"error":   err.Error(),
		})
		return
	}
	if err := whatsapp.GlobalWA.Client.FollowNewsletter(ctx, info.ID); err != nil {
		writeUDLJSON(w, http.StatusBadGateway, map[string]interface{}{
			"success":   false,
			"stage":     "follow",
			"name":      info.ThreadMeta.Name.Text,
			"jid":       info.ID.String(),
			"followers": info.ThreadMeta.SubscriberCount,
			"state":     string(info.State.Type),
			"error":     err.Error(),
		})
		return
	}
	writeUDLJSON(w, http.StatusOK, map[string]interface{}{
		"success":   true,
		"followed":  true,
		"name":      info.ThreadMeta.Name.Text,
		"jid":       info.ID.String(),
		"followers": info.ThreadMeta.SubscriberCount,
		"state":     string(info.State.Type),
	})
}
