package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/mediastore"
)

// A file sent to PostCC itself passes the proxy in front of it, and Cloudflare
// refuses a request over 100 MB. Where the media library is an object store, an
// assistant's file therefore goes straight there, as the browser's do, and a
// second request tells PostCC that it has arrived.

// createDirectMediaUpload answers create_media_upload for an object store. It
// returns nothing when the files are kept on this computer.
func (h *MCPHandler) createDirectMediaUpload(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	if h.mediaHandler == nil {
		return nil, nil
	}
	if _, ok := h.mediaHandler.storage.(mediastore.DirectUploadStorage); !ok {
		return nil, nil
	}
	var input struct {
		WorkspaceID string `json:"workspace_id"`
		Filename    string `json:"filename"`
		MimeType    string `json:"mime_type"`
		Size        int64  `json:"size"`
		AltText     string `json:"alt_text"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid create_media_upload arguments"}
	}
	if rpcErr := h.ensureWorkspaceEditAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if input.Size > MaxDirectMediaUploadBytes {
		return nil, &mcpError{Code: -32602, Message: "This file is larger than 5 GB. Ask the user to add it on the media page (get_dashboard_link)."}
	}
	request := &CreateMediaUploadSessionInput{}
	request.Body.WorkspaceID = input.WorkspaceID
	request.Body.Filename = input.Filename
	request.Body.MimeType = input.MimeType
	request.Body.Size = input.Size
	request.Body.AltText = strings.TrimSpace(input.AltText)
	session, err := h.mediaHandler.createMediaUploadSession(ctx, request)
	if err != nil {
		var status huma.StatusError
		if errors.As(err, &status) && status.GetStatus() < http.StatusInternalServerError {
			return nil, &mcpError{Code: -32602, Message: status.Error()}
		}
		return nil, &mcpError{Code: -32603, Message: "failed to prepare media upload"}
	}
	upload := session.Body.Upload
	expiresAt, err := time.Parse(time.RFC3339, upload.ExpiresAt)
	if err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to prepare media upload"}
	}
	// The token carries the id of the media it completes. Only its hash is
	// stored, so a token cannot be pointed at another file.
	token := uuid.NewString() + "." + session.Body.MediaID
	ticket := &models.MCPMediaUploadTicket{
		ID: uuid.NewString(), TicketHash: hashMCPMediaUploadTicket(token),
		WorkspaceID: input.WorkspaceID, UserID: userID,
		SessionID: middleware.GetSessionID(ctx), TokenID: middleware.GetTokenID(ctx), ClientID: middleware.GetClientID(ctx),
		Filename: cleanUploadFilename(input.Filename), MimeType: strings.TrimSpace(input.MimeType), Size: input.Size,
		ExpiresAt: expiresAt,
	}
	if _, err := h.db.NewInsert().Model(ticket).Exec(ctx); err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to prepare media upload"}
	}
	completeURL := h.uploadBaseURL() + "/mcp/media-upload/complete"
	authorization := "Upload " + token
	command := fmt.Sprintf(`curl -sS --fail-with-body -T "PATH_TO_FILE"%s "%s" && curl -sS --retry 60 --retry-delay 3 -X POST -H "Authorization: %s" "%s"`,
		curlHeaders(upload.Headers), upload.URL, authorization, completeURL)
	return map[string]any{
		"content": []mcpContent{{
			Type: "text",
			Text: "Run this once, with PATH_TO_FILE replaced by the file's path. It sends the file, then waits until it is checked. The last reply is the stored media; attach its id to the post.\n" + command,
		}},
		"structuredContent": map[string]any{
			"upload":     map[string]any{"method": upload.Method, "url": upload.URL, "headers": upload.Headers},
			"complete":   map[string]any{"method": http.MethodPost, "url": completeURL, "headers": map[string]string{"Authorization": authorization}},
			"command":    command,
			"expires_at": upload.ExpiresAt,
		},
	}, nil
}

// curlHeaders writes the signed headers; curl sets the length and host itself.
func curlHeaders(headers map[string]string) string {
	names := make([]string, 0, len(headers))
	for name := range headers {
		if !strings.EqualFold(name, "Content-Length") && !strings.EqualFold(name, "Host") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var line strings.Builder
	for _, name := range names {
		fmt.Fprintf(&line, ` -H "%s: %s"`, name, headers[name])
	}
	return line.String()
}

// completeDirectMediaUpload adds a file that has arrived in the object store to
// the media library. While a large one is still being checked it answers 503,
// which curl --retry repeats.
func (h *MCPHandler) completeDirectMediaUpload(c echo.Context) error {
	refuse := func(status int, message string) error {
		return c.JSON(status, map[string]string{fieldError: message})
	}
	if h.mediaHandler == nil {
		return refuse(http.StatusNotFound, "media upload is not configured")
	}
	token := strings.TrimSpace(strings.TrimPrefix(c.Request().Header.Get(echo.HeaderAuthorization), "Upload "))
	_, mediaID, found := strings.Cut(token, ".")
	if !found || mediaID == "" {
		return refuse(http.StatusUnauthorized, "missing upload ticket")
	}
	now := time.Now().UTC()
	var ticket models.MCPMediaUploadTicket
	err := h.db.NewSelect().Model(&ticket).
		Where("ticket_hash = ?", hashMCPMediaUploadTicket(token)).
		Where("consumed_at IS NULL").
		Where("expires_at > ?", now).
		Scan(c.Request().Context())
	if errors.Is(err, sql.ErrNoRows) {
		return refuse(http.StatusUnauthorized, "upload ticket is invalid, expired, or already used")
	}
	if err != nil {
		return refuse(http.StatusInternalServerError, "failed to validate upload ticket")
	}
	principal, err := h.localUploadTicketPrincipal(c.Request().Context(), ticket, now)
	if err != nil {
		return refuse(http.StatusUnauthorized, err.Error())
	}
	ctx := contextWithMCPPrincipal(c.Request().Context(), principal)
	if rpcErr := h.ensureWorkspaceEditAccess(ctx, ticket.UserID, ticket.WorkspaceID); rpcErr != nil {
		return refuse(http.StatusForbidden, "upload workspace is no longer accessible")
	}
	result, err := h.mediaHandler.completeDirectMediaUpload(ctx, ticket.UserID, ticket.WorkspaceID, mediaID, true)
	if errors.Is(err, errDirectUploadVerifying) {
		c.Response().Header().Set("Retry-After", directUploadVerifyRetryAfterSeconds)
		return refuse(http.StatusServiceUnavailable, "The file is still being checked. Send this request again in a few seconds.")
	}
	if err != nil {
		var status huma.StatusError
		if errors.As(err, &status) {
			return refuse(status.GetStatus(), status.Error())
		}
		return refuse(http.StatusInternalServerError, "failed to complete media upload")
	}
	if _, err := h.db.NewUpdate().Model(&ticket).Set("consumed_at = ?", now).WherePK().Exec(ctx); err != nil {
		return refuse(http.StatusInternalServerError, "failed to complete media upload")
	}
	return c.JSON(http.StatusCreated, result)
}
