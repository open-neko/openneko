package webfront

import (
	"net/http"
	"slices"
)

var voiceLanguages = []string{"en", "ar"}

func (a *API) voiceSettingsGet(w http.ResponseWriter, r *http.Request) {
	act, err := a.currentActor(r.Context(), r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var language *string
	autoSend := true
	if err := noRows(a.DB.QueryRow(r.Context(), `select voice_language, voice_auto_send from app_user where org_id = $1 and id = $2`,
		act.OrgID, act.UserID).Scan(&language, &autoSend)); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"language": language, "autoSend": autoSend})
}

func (a *API) voiceSettingsPut(w http.ResponseWriter, r *http.Request) {
	act, err := a.currentActor(r.Context(), r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	body, _ := readBody(r)
	var language *string
	var autoSend *bool
	if _, given := field(body, "language"); given {
		v, _ := fieldString(body, "language")
		if !slices.Contains(voiceLanguages, v) {
			sendError(w, http.StatusBadRequest, "language must be en or ar")
			return
		}
		language = &v
	}
	if _, given := field(body, "autoSend"); given {
		v, ok := fieldBool(body, "autoSend")
		if !ok {
			sendError(w, http.StatusBadRequest, "autoSend must be true or false")
			return
		}
		autoSend = &v
	}
	if language == nil && autoSend == nil {
		sendError(w, http.StatusBadRequest, "send a language or autoSend")
		return
	}
	var saved *string
	var send bool
	rows, err := a.DB.Query(r.Context(), `update app_user set voice_language = coalesce($3, voice_language),
		voice_auto_send = coalesce($4, voice_auto_send), updated_at = now()
		where org_id = $1 and id = $2 returning voice_language, voice_auto_send`, act.OrgID, act.UserID, language, autoSend)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			a.fail(w, r, err)
			return
		}
		sendError(w, http.StatusNotFound, "no user")
		return
	}
	if err := rows.Scan(&saved, &send); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"language": saved, "autoSend": send})
}
