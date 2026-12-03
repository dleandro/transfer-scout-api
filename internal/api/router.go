// Package api implements the Transfer Scout REST API.
package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/httprate"
	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// requestTimeout bounds how long any single request may take.
const requestTimeout = 10 * time.Second

// rumoursRateLimit caps requests per IP to /api/v1 — the GET endpoints
// stay public/unauthenticated by design, but sit in front of a free-tier
// database, so this is cheap insurance against scraping or accidental
// hammering rather than an access-control mechanism. Mutating endpoints
// (comments, reactions) get their own, stricter, per-user limiter on top
// of this one. /health sits outside this group so health probes are never
// throttled.
const rumoursRateLimit = 60 // requests per minute per IP

// mutationsRateLimit caps authenticated mutating requests (comments,
// reactions) per user — much stricter than rumoursRateLimit, and keyed by
// user id rather than IP now that auth exists, since multiple users can
// share an IP (NAT) and a single spammer with one account is what this
// guards against.
const mutationsRateLimit = 10 // requests per minute per user

// maxRequestBodyBytes caps every JSON request body this API decodes
// (comments, id_token) via http.MaxBytesReader — ample for both, and
// keeps a client from making the server buffer an arbitrarily large body
// before any validation runs.
const maxRequestBodyBytes = 64 * 1024

const gzipLevel = 5

// Store is the subset of store.Store the API needs. Defined here (rather
// than depending on the concrete *store.Store) so Server can be exercised
// in tests against a fake, without a real Postgres connection — mirrors
// the pattern already used in internal/ingest.
type Store interface {
	ListRumours(ctx context.Context, limit, offset int, filter store.RumourFilter, viewerID *uuid.UUID) ([]store.RumourFeedItem, bool, error)
	GetRumourByID(ctx context.Context, id uuid.UUID, viewerID *uuid.UUID) (*store.RumourFeedItem, []store.RumourEventItem, error)
	RumourExists(ctx context.Context, id uuid.UUID) (bool, error)
	ListClubs(ctx context.Context, viewerID *uuid.UUID, leagueID *uuid.UUID) ([]store.ClubFeedItem, error)
	ListPlayers(ctx context.Context) ([]models.Player, error)
	ListLeagues(ctx context.Context, viewerID *uuid.UUID) ([]store.LeagueFeedItem, error)
	Ping(ctx context.Context) error
	UpsertUser(ctx context.Context, googleSub, email, displayName, avatarURL string) (*models.User, error)
	CreateComment(ctx context.Context, rumourID, userID uuid.UUID, body string) (*models.Comment, error)
	ListComments(ctx context.Context, rumourID uuid.UUID, limit, offset int) (comments []models.Comment, hasMore bool, err error)
	UpdateComment(ctx context.Context, commentID, userID uuid.UUID, body string) (*models.Comment, error)
	DeleteComment(ctx context.Context, commentID, userID uuid.UUID) error
	LikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error
	UnlikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error
	DislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error
	UndislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error
	FollowClub(ctx context.Context, userID, clubID uuid.UUID) error
	UnfollowClub(ctx context.Context, userID, clubID uuid.UUID) error
	FollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error
	UnfollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error
	ApplySubscriptionEvent(ctx context.Context, e store.SubscriptionEvent) error
	GetEntitlement(ctx context.Context, userID uuid.UUID) (store.Entitlement, error)
}

// GoogleVerifier is the subset of *auth.GoogleVerifier the API needs.
// Defined here (rather than depending on the concrete type) so Server can be
// exercised in tests against a fake, without a real OIDC discovery fetch or
// network call to Google — same reason Store is an interface.
type GoogleVerifier interface {
	Verify(ctx context.Context, rawIDToken string) (*auth.GoogleClaims, error)
}

type Server struct {
	store          Store
	authSecret     string
	googleVerifier GoogleVerifier
	billing        BillingConfig
	// now is the clock webhook signatures are checked against; a field so
	// tests can sign with a fixed past timestamp.
	now func() time.Time
}

func NewServer(s Store, authSecret string, googleVerifier GoogleVerifier) *Server {
	return &Server{store: s, authSecret: authSecret, googleVerifier: googleVerifier, now: time.Now}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(requestTimeout))

	// Not /healthz: Cloud Run reserves paths ending in "z" on *.run.app, so
	// Google's front end answers them with its own HTML 404 and the request
	// never reaches the container.
	r.Get("/health", s.handleHealth)

	// Outside /api/v1: Paddle's servers are the caller, so the per-IP rate
	// limit and bearer auth do not apply; the signature is the auth.
	r.Post("/webhooks/paddle", s.handlePaddleWebhook)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.Compress(gzipLevel, "application/json"))
		r.Use(httprate.LimitByIP(rumoursRateLimit, time.Minute))
		// OptionalAuth lets handleListRumours/handleGetRumour populate
		// liked_by_me for a recognized caller while staying public —
		// see auth.OptionalAuth for the anonymous-fallback behavior.
		r.Use(auth.OptionalAuth(s.authSecret))
		r.Get("/rumours", s.handleListRumours)
		r.Get("/rumours/{id}", s.handleGetRumour)
		r.Get("/clubs", s.handleListClubs)
		r.Get("/players", s.handleListPlayers)
		r.Get("/leagues", s.handleListLeagues)
		r.Get("/rumours/{id}/comments", s.handleListComments)
		r.Post("/auth/google", s.handleGoogleAuth)

		// Authenticated reads: not under the mutations limiter, since the
		// web asks for premium status while rendering pages.
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAuth(s.authSecret))
			r.Get("/me/premium", s.handleGetPremium)
		})

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAuth(s.authSecret))
			r.Use(httprate.LimitBy(mutationsRateLimit, time.Minute, auth.KeyByUserID))
			r.Post("/me/billing/checkout", s.handleCreateCheckout)
			r.Post("/me/billing/portal", s.handleCreatePortalSession)
			r.Post("/rumours/{id}/comments", s.handleCreateComment)
			r.Patch("/comments/{id}", s.handleUpdateComment)
			r.Delete("/comments/{id}", s.handleDeleteComment)
			r.Post("/rumours/{id}/like", s.handleLikeRumour)
			r.Delete("/rumours/{id}/like", s.handleUnlikeRumour)
			r.Post("/rumours/{id}/dislike", s.handleDislikeRumour)
			r.Delete("/rumours/{id}/dislike", s.handleUndislikeRumour)
			r.Post("/clubs/{id}/follow", s.handleFollowClub)
			r.Delete("/clubs/{id}/follow", s.handleUnfollowClub)
			r.Post("/leagues/{id}/follow", s.handleFollowLeague)
			r.Delete("/leagues/{id}/follow", s.handleUnfollowLeague)
		})
	})

	return r
}
