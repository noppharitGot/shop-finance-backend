package httpapi

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/user/shop-finance-manager/internal/auth"
	"github.com/user/shop-finance-manager/internal/store"
)

type AuthHandler struct {
	Store           *store.Store
	JWTSecret       string
	UserFromContext func(rctx context.Context) auth.Claims
}

type lineExchangeRequest struct {
	Ticket string `json:"ticket"`
	Next   string `json:"next"`
}

type lineLinkRequest struct {
	LineUserID  string `json:"line_user_id"`
	DisplayName string `json:"display_name"`
	PictureURL  string `json:"picture_url"`
	LinkSource  string `json:"link_source"`
}

type lineAuthUserResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type lineLinkChallengeResponse struct {
	ChallengeCode string               `json:"challenge_code"`
	ExpiresAt     string               `json:"expires_at"`
	LineMessage   string               `json:"line_message"`
	TargetUser    lineAuthUserResponse `json:"target_user"`
}

type lineIdentityResponse struct {
	LineUserID      string `json:"line_user_id"`
	UserID          int64  `json:"user_id"`
	LinkedAt        string `json:"linked_at"`
	LastSeenAt      string `json:"last_seen_at"`
	RevokedAt       string `json:"revoked_at"`
	LinkSource      string `json:"link_source"`
	LineDisplayName string `json:"line_display_name"`
	LinePictureURL  string `json:"line_picture_url"`
}

type lineExchangeResponse struct {
	Token      string               `json:"token"`
	User       lineAuthUserResponse `json:"user"`
	LineUserID string               `json:"line_user_id"`
	Next       string               `json:"next"`
	Linked     bool                 `json:"linked"`
	AutoLinked bool                 `json:"auto_linked"`
}

func (h AuthHandler) HandleSetupStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	userCount, err := h.Store.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to count users")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":      userCount > 0,
		"register_allowed": userCount == 0,
		"user_count":       userCount,
	})
}

func (h AuthHandler) HandleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	if err := decodeJSON(r, &req); err != nil {
		log.Printf("auth register rejected ip=%s ua=%q error=%q", requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	hashedPassword, err := auth.HashPassword(req.Password)
	if err != nil {
		log.Printf("auth register rejected username=%q ip=%s ua=%q error=%q", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	user, err := h.Store.CreateInitialUser(req.Username, hashedPassword)
	if err != nil {
		if errors.Is(err, store.ErrSetupAlreadyComplete) {
			log.Printf("auth register blocked username=%q ip=%s ua=%q reason=setup-complete", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r))
			writeError(w, http.StatusConflict, "setup already completed; please sign in")
			return
		}
		log.Printf("auth register failed username=%q ip=%s ua=%q error=%q", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	token, err := auth.CreateToken(h.JWTSecret, user.ID, user.Username)
	if err != nil {
		log.Printf("auth register token issue failed username=%q user_id=%d ip=%s ua=%q", user.Username, user.ID, requestClientIP(r), requestUserAgent(r))
		writeError(w, http.StatusInternalServerError, "failed to issue token")
		return
	}

	log.Printf("auth register success username=%q user_id=%d ip=%s ua=%q", user.Username, user.ID, requestClientIP(r), requestUserAgent(r))

	writeJSON(w, http.StatusCreated, map[string]any{
		"token": token,
		"user":  user,
	})
}

func (h AuthHandler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	if err := decodeJSON(r, &req); err != nil {
		log.Printf("auth login rejected ip=%s ua=%q error=%q", requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	user, err := h.Store.GetUserByUsername(req.Username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			userCount, countErr := h.Store.CountUsers()
			if countErr == nil && userCount == 0 {
				log.Printf("auth login blocked username=%q ip=%s ua=%q reason=setup-not-complete", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r))
				writeError(w, http.StatusConflict, "setup not completed; register the first account")
				return
			}
			log.Printf("auth login failed username=%q ip=%s ua=%q reason=user-not-found", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r))
			writeError(w, http.StatusUnauthorized, "invalid username or password")
			return
		}
		log.Printf("auth login failed username=%q ip=%s ua=%q error=%q", strings.TrimSpace(req.Username), requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to load user")
		return
	}

	if err := auth.ComparePassword(user.PasswordHash, req.Password); err != nil {
		log.Printf("auth login failed username=%q user_id=%d ip=%s ua=%q reason=invalid-password", user.Username, user.ID, requestClientIP(r), requestUserAgent(r))
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	token, err := auth.CreateToken(h.JWTSecret, user.ID, user.Username)
	if err != nil {
		log.Printf("auth login token issue failed username=%q user_id=%d ip=%s ua=%q", user.Username, user.ID, requestClientIP(r), requestUserAgent(r))
		writeError(w, http.StatusInternalServerError, "failed to issue token")
		return
	}

	log.Printf("auth login success username=%q user_id=%d ip=%s ua=%q", user.Username, user.ID, requestClientIP(r), requestUserAgent(r))

	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user": map[string]any{
			"id":         user.ID,
			"username":   user.Username,
			"created_at": user.CreatedAt,
		},
	})
}

func (h AuthHandler) HandleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	claims := claimsFromContext(r.Context(), h.UserFromContext)
	if claims.UserID == 0 || claims.Username == "" {
		log.Printf("auth session rejected ip=%s ua=%q reason=missing-claims", requestClientIP(r), requestUserAgent(r))
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}

	log.Printf("auth session ok username=%q user_id=%d ip=%s ua=%q", claims.Username, claims.UserID, requestClientIP(r), requestUserAgent(r))

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":       claims.UserID,
			"username": claims.Username,
		},
	})
}

func (h AuthHandler) HandleLineStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"entry":           "/r/[ticket]",
		"exchange_route":  "/auth/line/exchange",
		"challenge_route": "/auth/line/challenge",
		"link_route":      "/auth/line/link",
		"unlink_route":    "/auth/line/unlink",
		"fallback_route":  "/login",
		"default_next":    "/receipts",
		"ticket_ttl":      "15m",
	})
}

func (h AuthHandler) HandleLineChallengeCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}

	claims := claimsFromContext(r.Context(), h.UserFromContext)
	if claims.UserID == 0 || claims.Username == "" {
		writeError(w, http.StatusUnauthorized, "missing session")
		return
	}

	expiresAt := time.Now().Add(15 * time.Minute)
	code, challenge, err := h.Store.CreateLineLinkChallenge(claims.UserID, expiresAt)
	if err != nil {
		log.Printf("auth line challenge create failed username=%q user_id=%d ip=%s ua=%q error=%q", claims.Username, claims.UserID, requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to create line link challenge")
		return
	}

	targetUser := lineAuthUserResponse{ID: claims.UserID, Username: claims.Username}
	if err := h.Store.RecordAuthEvent("line_identity_challenge_create", &claims.UserID, "", requestClientIP(r), requestUserAgent(r), map[string]any{
		"challenge_code": code,
		"expires_at":     challenge.ExpiresAt,
	}); err != nil {
		log.Printf("auth line challenge audit failed username=%q user_id=%d error=%q", claims.Username, claims.UserID, err.Error())
	}

	formattedCode := store.FormatLineLinkChallengeCode(code)
	writeJSON(w, http.StatusOK, lineLinkChallengeResponse{
		ChallengeCode: formattedCode,
		ExpiresAt:     challenge.ExpiresAt,
		LineMessage:   "ส่งข้อความนี้ใน LINE OA: ผูก " + formattedCode,
		TargetUser:    targetUser,
	})
}

func (h AuthHandler) HandleLineStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}

	claims := claimsFromContext(r.Context(), h.UserFromContext)
	if claims.UserID == 0 || claims.Username == "" {
		writeError(w, http.StatusUnauthorized, "missing session")
		return
	}

	identity, err := h.Store.GetLineIdentityByUserID(claims.UserID)
	if err != nil {
		if errors.Is(err, store.ErrLineIdentityNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{
				"linked": false,
				"user": lineAuthUserResponse{
					ID:       claims.UserID,
					Username: claims.Username,
				},
				"line_identity": nil,
			})
			return
		}
		log.Printf("auth line status failed username=%q user_id=%d ip=%s ua=%q error=%q", claims.Username, claims.UserID, requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to load line account")
		return
	}

	if strings.TrimSpace(identity.RevokedAt) != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"linked": false,
			"user": lineAuthUserResponse{
				ID:       claims.UserID,
				Username: claims.Username,
			},
			"line_identity": nil,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"linked": true,
		"user": lineAuthUserResponse{
			ID:       claims.UserID,
			Username: claims.Username,
		},
		"line_identity": lineIdentityResponse{
			LineUserID:      identity.LineUserID,
			UserID:          identity.UserID,
			LinkedAt:        identity.LinkedAt,
			LastSeenAt:      identity.LastSeenAt,
			RevokedAt:       identity.RevokedAt,
			LinkSource:      identity.LinkSource,
			LineDisplayName: identity.LineDisplayName,
			LinePictureURL:  identity.LinePictureURL,
		},
	})
}

func (h AuthHandler) HandleLineExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}

	var req lineExchangeRequest
	if err := decodeJSON(r, &req); err != nil {
		log.Printf("auth line exchange rejected ip=%s ua=%q error=%q", requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	consumed, err := h.Store.ConsumeLineLoginTicket(req.Ticket, requestClientIP(r), requestUserAgent(r), "line_sso")
	if err != nil {
		if errors.Is(err, store.ErrLineTicketInvalid) {
			log.Printf("auth line exchange failed ip=%s ua=%q reason=invalid-ticket", requestClientIP(r), requestUserAgent(r))
			writeError(w, http.StatusUnauthorized, "invalid or expired ticket")
			return
		}
		log.Printf("auth line exchange failed ip=%s ua=%q error=%q", requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to exchange line ticket")
		return
	}

	lineUserID := strings.TrimSpace(consumed.LineUserID)
	identity, identityErr := h.Store.GetLineIdentityByLineUserID(lineUserID)
	autoLinked := false
	linked := false

	if identityErr != nil {
		if errors.Is(identityErr, store.ErrLineIdentityNotFound) {
			userCount, countErr := h.Store.CountUsers()
			if countErr != nil {
				log.Printf("auth line exchange failed line_user_id=%q ip=%s ua=%q error=%q", lineUserID, requestClientIP(r), requestUserAgent(r), countErr.Error())
				writeError(w, http.StatusInternalServerError, "failed to resolve user mapping")
				return
			}
			if userCount != 1 {
				log.Printf("auth line exchange rejected line_user_id=%q ip=%s ua=%q reason=unlinked", lineUserID, requestClientIP(r), requestUserAgent(r))
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":      "line account is not linked to any app user",
					"needs_link": true,
					"next":       sanitizeNextPath(req.Next, "/receipts"),
				})
				return
			}

			soleUser, soleErr := h.Store.GetFirstUser()
			if soleErr != nil {
				log.Printf("auth line exchange failed line_user_id=%q ip=%s ua=%q error=%q", lineUserID, requestClientIP(r), requestUserAgent(r), soleErr.Error())
				writeError(w, http.StatusInternalServerError, "failed to resolve user mapping")
				return
			}

			identity, err = h.Store.BindLineIdentity(lineUserID, soleUser.ID, "auto", "", "")
			if err != nil {
				if errors.Is(err, store.ErrLineIdentityConflict) {
					writeJSON(w, http.StatusConflict, map[string]any{
						"error":      "line account is not linked to any app user",
						"needs_link": true,
						"next":       sanitizeNextPath(req.Next, "/receipts"),
					})
					return
				}
				log.Printf("auth line exchange failed line_user_id=%q ip=%s ua=%q error=%q", lineUserID, requestClientIP(r), requestUserAgent(r), err.Error())
				writeError(w, http.StatusInternalServerError, "failed to link line account")
				return
			}
			autoLinked = true
		} else {
			log.Printf("auth line exchange failed line_user_id=%q ip=%s ua=%q error=%q", lineUserID, requestClientIP(r), requestUserAgent(r), identityErr.Error())
			writeError(w, http.StatusInternalServerError, "failed to resolve line account")
			return
		}
	} else if strings.TrimSpace(identity.RevokedAt) != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":      "line account link was revoked",
			"needs_link": true,
			"next":       sanitizeNextPath(req.Next, "/receipts"),
		})
		return
	}

	if identity.ID > 0 {
		linked = true
		if err := h.Store.TouchLineIdentity(lineUserID); err != nil {
			log.Printf("auth line exchange touch failed line_user_id=%q ip=%s ua=%q error=%q", lineUserID, requestClientIP(r), requestUserAgent(r), err.Error())
		}
	}

	user, err := h.Store.GetUserByID(identity.UserID)
	if err != nil {
		log.Printf("auth line exchange failed line_user_id=%q user_id=%d ip=%s ua=%q error=%q", lineUserID, identity.UserID, requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to load linked user")
		return
	}

	token, err := auth.CreateToken(h.JWTSecret, user.ID, user.Username)
	if err != nil {
		log.Printf("auth line exchange token issue failed line_user_id=%q user_id=%d ip=%s ua=%q", lineUserID, user.ID, requestClientIP(r), requestUserAgent(r))
		writeError(w, http.StatusInternalServerError, "failed to issue token")
		return
	}

	log.Printf("auth line exchange success line_user_id=%q username=%q user_id=%d linked=%v auto_linked=%v ip=%s ua=%q", lineUserID, user.Username, user.ID, linked, autoLinked, requestClientIP(r), requestUserAgent(r))
	userID := user.ID
	if err := h.Store.RecordAuthEvent("line_sso_exchange", &userID, lineUserID, requestClientIP(r), requestUserAgent(r), map[string]any{
		"linked":      linked,
		"auto_linked": autoLinked,
		"next":        sanitizeNextPath(req.Next, "/receipts"),
	}); err != nil {
		log.Printf("auth line exchange audit failed line_user_id=%q user_id=%d error=%q", lineUserID, user.ID, err.Error())
	}

	writeJSON(w, http.StatusOK, lineExchangeResponse{
		Token: token,
		User: lineAuthUserResponse{
			ID:       user.ID,
			Username: user.Username,
		},
		LineUserID: lineUserID,
		Next:       sanitizeNextPath(req.Next, "/receipts"),
		Linked:     linked,
		AutoLinked: autoLinked,
	})
}

func (h AuthHandler) HandleLineLink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}

	claims := claimsFromContext(r.Context(), h.UserFromContext)
	if claims.UserID == 0 || claims.Username == "" {
		writeError(w, http.StatusUnauthorized, "missing session")
		return
	}

	var req lineLinkRequest
	if err := decodeJSON(r, &req); err != nil {
		log.Printf("auth line link rejected username=%q user_id=%d ip=%s ua=%q error=%q", claims.Username, claims.UserID, requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	identity, err := h.Store.BindLineIdentity(req.LineUserID, claims.UserID, req.LinkSource, req.DisplayName, req.PictureURL)
	if err != nil {
		if errors.Is(err, store.ErrLineIdentityConflict) {
			writeError(w, http.StatusConflict, "line account already linked to another user")
			return
		}
		log.Printf("auth line link failed username=%q user_id=%d line_user_id=%q ip=%s ua=%q error=%q", claims.Username, claims.UserID, strings.TrimSpace(req.LineUserID), requestClientIP(r), requestUserAgent(r), err.Error())
		writeError(w, http.StatusInternalServerError, "failed to link line account")
		return
	}

	log.Printf("auth line link success username=%q user_id=%d line_user_id=%q ip=%s ua=%q", claims.Username, claims.UserID, identity.LineUserID, requestClientIP(r), requestUserAgent(r))
	userID := claims.UserID
	if err := h.Store.RecordAuthEvent("line_identity_link", &userID, identity.LineUserID, requestClientIP(r), requestUserAgent(r), map[string]any{
		"link_source":       identity.LinkSource,
		"line_display_name": identity.LineDisplayName,
		"line_picture_url":  identity.LinePictureURL,
	}); err != nil {
		log.Printf("auth line link audit failed username=%q user_id=%d line_user_id=%q error=%q", claims.Username, claims.UserID, identity.LineUserID, err.Error())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"linked": true,
		"line_identity": map[string]any{
			"line_user_id":      identity.LineUserID,
			"user_id":           identity.UserID,
			"linked_at":         identity.LinkedAt,
			"last_seen_at":      identity.LastSeenAt,
			"revoked_at":        identity.RevokedAt,
			"link_source":       identity.LinkSource,
			"line_display_name": identity.LineDisplayName,
			"line_picture_url":  identity.LinePictureURL,
		},
	})
}

func (h AuthHandler) HandleLineUnlink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}

	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}

	claims := claimsFromContext(r.Context(), h.UserFromContext)
	if claims.UserID == 0 || claims.Username == "" {
		writeError(w, http.StatusUnauthorized, "missing session")
		return
	}

	var req lineLinkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	lineUserID := strings.TrimSpace(req.LineUserID)
	if lineUserID == "" {
		identity, err := h.Store.GetLineIdentityByUserID(claims.UserID)
		if err != nil {
			if errors.Is(err, store.ErrLineIdentityNotFound) {
				writeError(w, http.StatusNotFound, "line account not linked")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load line account")
			return
		}
		lineUserID = identity.LineUserID
	}

	if err := h.Store.RevokeLineIdentity(lineUserID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to unlink line account")
		return
	}

	log.Printf("auth line unlink success username=%q user_id=%d line_user_id=%q ip=%s ua=%q", claims.Username, claims.UserID, lineUserID, requestClientIP(r), requestUserAgent(r))
	userID := claims.UserID
	if err := h.Store.RecordAuthEvent("line_identity_unlink", &userID, lineUserID, requestClientIP(r), requestUserAgent(r), nil); err != nil {
		log.Printf("auth line unlink audit failed username=%q user_id=%d line_user_id=%q error=%q", claims.Username, claims.UserID, lineUserID, err.Error())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"unlinked":     true,
		"line_user_id": lineUserID,
	})
}

func sanitizeNextPath(nextPath, fallback string) string {
	nextPath = strings.TrimSpace(nextPath)
	if nextPath == "" || !strings.HasPrefix(nextPath, "/") || strings.HasPrefix(nextPath, "//") || strings.HasPrefix(nextPath, "/login") {
		return fallback
	}

	return nextPath
}

func requestClientIP(r *http.Request) string {
	for _, header := range []string{"CF-Connecting-IP", "X-Forwarded-For", "X-Real-IP"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		if header == "X-Forwarded-For" {
			parts := strings.Split(value, ",")
			if len(parts) > 0 {
				return strings.TrimSpace(parts[0])
			}
		}
		return value
	}

	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}

	return strings.TrimSpace(r.RemoteAddr)
}

func requestUserAgent(r *http.Request) string {
	return strings.TrimSpace(r.UserAgent())
}
