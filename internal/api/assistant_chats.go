package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"moorage/internal/store"
)

// ---- assistant chat history on the server (Patch 7) ---------------------------------
//
// Per signed-in user, like memory: API tokens, the local CLI and the demo visitor
// have no history. Only user/assistant text is stored (never attachments,
// thinking or tool results); the browser saves the transcript after each answer
// and can reopen, continue or delete it from the panel or the assistant page.
// Another user's chat id answers 404, so ids never leak across users.

type assistantChatSaveReq struct {
	HostID   string `json:"hostId"`
	Stack    string `json:"stack"`
	Messages []struct {
		Role string `json:"role"`
		Text string `json:"text"`
	} `json:"messages"`
}

// cleanChatSave validates a transcript in every shape the browser (or a hand
// rolled client) can send: roles, emptiness, per-message and total size, and
// the host/stack labels. It returns the store shape or a user-facing message.
func cleanChatSave(req assistantChatSaveReq) (hostID, stack string, msgs []store.AssistantChatMessage, msg string) {
	hostID, stack = strings.TrimSpace(req.HostID), strings.TrimSpace(req.Stack)
	for _, label := range []string{hostID, stack} {
		if len([]rune(label)) > 128 {
			return "", "", nil, "That host or stack name is too long."
		}
		for _, r := range label {
			if unicode.IsControl(r) {
				return "", "", nil, "That host or stack name is not plain text."
			}
		}
	}
	if len(req.Messages) == 0 {
		return "", "", nil, "There is nothing to save yet."
	}
	if len(req.Messages) > store.MaxAssistantChatMessages {
		return "", "", nil, fmt.Sprintf("A saved chat has at most %d messages. Start a new chat.", store.MaxAssistantChatMessages)
	}
	total := 0
	for _, m := range req.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			return "", "", nil, "A saved message is from you or from the assistant."
		}
		if strings.TrimSpace(m.Text) == "" {
			return "", "", nil, "A saved message is not empty."
		}
		if len(m.Text) > assistantMaxMessageBytes {
			return "", "", nil, "A message is longer than 32 KiB and cannot be saved."
		}
		total += len(m.Text)
		msgs = append(msgs, store.AssistantChatMessage{Role: m.Role, Text: m.Text})
	}
	if total > assistantMaxMessageBytes*assistantMaxMessages {
		return "", "", nil, "This conversation is too long to save. Start a new chat."
	}
	return hostID, stack, msgs, ""
}

func chatPathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "Invalid chat.")
		return 0, false
	}
	return id, true
}

func (s *Server) listAssistantChats(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.accountOwner(w, r, "Assistant chat history needs a signed-in user account.")
	if !ok {
		return
	}
	chats, err := s.store.AssistantChats(r.Context(), userID)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats, "max": store.MaxAssistantChats})
}

func (s *Server) saveAssistantChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.accountOwner(w, r, "Assistant chat history needs a signed-in user account.")
	if !ok {
		return
	}
	var id int64
	if r.PathValue("id") != "" {
		var okID bool
		if id, okID = chatPathID(w, r); !okID {
			return
		}
	}
	var req assistantChatSaveReq
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20) // text only, bounded by cleanChatSave
	if !readJSON(w, r, &req) {
		return
	}
	hostID, stack, msgs, msg := cleanChatSave(req)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	chat, err := s.store.SaveAssistantChat(r.Context(), userID, id, hostID, stack, msgs)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Chat not found.")
		return
	}
	if err != nil {
		s.engErr(w, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"chat": chat})
}

func (s *Server) getAssistantChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.accountOwner(w, r, "Assistant chat history needs a signed-in user account.")
	if !ok {
		return
	}
	id, ok := chatPathID(w, r)
	if !ok {
		return
	}
	chat, msgs, err := s.store.AssistantChatWithMessages(r.Context(), userID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Chat not found.")
		return
	}
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat, "messages": msgs})
}

func (s *Server) deleteAssistantChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.accountOwner(w, r, "Assistant chat history needs a signed-in user account.")
	if !ok {
		return
	}
	id, ok := chatPathID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteAssistantChat(r.Context(), userID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Chat not found.")
		return
	} else if err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("assistant chat deleted", "user", currentUser(r).Username, "id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) clearAssistantChats(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.accountOwner(w, r, "Assistant chat history needs a signed-in user account.")
	if !ok {
		return
	}
	n, err := s.store.ClearAssistantChats(r.Context(), userID)
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("assistant chats cleared", "user", currentUser(r).Username, "count", n)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}
