// Package api provides the REST and WebSocket interface.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/graph"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/secret"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

type Server struct {
	// AdminModeDefault: staff start in admin mode when they never switched it (tests; production: off)
	AdminModeDefault bool
	Cfg              config.Config
	DB               *db.DB
	RDB              *redis.Client
	Sessions         *auth.Sessions
	Entra            *auth.Entra
	Engine           *game.Engine
	Hub              *realtime.Hub
	Board            *leaderboard.Board
	Storage          storage.Store
	Box              *secret.Box
	Queue            *jobs.Queue
	Syncer           *graph.Syncer
	Mailer           mailer.Mailer // login codes / password reset (manual tenants)

	tenantMu    sync.Mutex
	tenantCache map[uuid.UUID]tenantEntry
	slugCache   map[string]slugEntry // subdomain mode: tenant hosts

	userMu      sync.Mutex
	activeCache map[uuid.UUID]time.Time // account last confirmed as active
	photoCache  map[uuid.UUID]photoEntry

	root http.Handler // the router built by Router() (MCP tool calls are dispatched through it)

	push pushState // Web Push: VAPID keys + delivery client (push.go)

	draining atomic.Bool // shutdown started → /readyz returns 503
}

// StartDrain: SIGTERM received – no longer ready from now on (Kubernetes removes the pod from the endpoints),
// but ongoing and new requests are still served until http.Server.Shutdown kicks in.
func (s *Server) StartDrain() { s.draining.Store(true) }

// readyz: readiness probe – Postgres and Redis reachable (short timeout) and not shutting down.
// The liveness probe stays /healthz (no dependencies: a DB outage should not trigger restarts).
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.draining.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "draining"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.DB.Sys.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "postgres"})
		return
	}
	if err := s.RDB.Ping(ctx).Err(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "redis"})
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

type tenantEntry struct {
	t      store.Tenant
	loaded time.Time
}

func (s *Server) Router() http.Handler {
	s.tenantCache = map[uuid.UUID]tenantEntry{}
	r := chi.NewRouter()
	// logContext before requestLogger and requestLogger before Recoverer: panics (→ 500) are logged with request data
	r.Use(middleware.RealIP, middleware.RequestID, logContext, requestLogger, middleware.Recoverer, securityHeaders, s.withHost)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	r.Get("/readyz", s.readyz)
	// OAuth metadata for MCP clients (oauth.go): at the host root (ingress + Next.js rewrite route them here)
	r.Group(func(r chi.Router) {
		r.Use(oauthCORS)
		r.Get("/.well-known/oauth-protected-resource", s.protectedResourceMetadata)
		r.Get("/.well-known/oauth-protected-resource/*", s.protectedResourceMetadata)
		r.Get("/.well-known/oauth-authorization-server", s.authServerMetadata)
		r.Get("/.well-known/oauth-authorization-server/*", s.authServerMetadata)
		r.Options("/.well-known/*", func(w http.ResponseWriter, r *http.Request) {})
	})

	r.Route("/api", func(r chi.Router) {
		r.Use(s.csrf, s.rateLimit)
		r.Get("/auth/config", s.authConfig)
		r.Get("/public/privacy", s.publicPrivacy) // product website: privacy notice + legal notice page
		r.Get("/auth/tenant/{slug}", s.tenantLogin)
		r.Post("/auth/discover", s.authDiscover)
		r.Get("/auth/entra/start", s.entraStart)
		r.Get("/auth/entra/callback", s.entraCallback)
		r.Get("/auth/dev/users", s.devUsers)
		r.Post("/auth/dev/login", s.devLogin)
		r.Post("/auth/ref", s.setRef)
		r.Post("/auth/logout", s.logout)
		r.Post("/auth/local/login", s.localLogin)
		r.Post("/auth/local/totp", s.localTOTP)
		r.Post("/auth/local/login/code", s.localLoginCode)  // weak password: email code as second step (login_levels.go)
		r.Post("/auth/password/check", s.authPasswordCheck) // strength meter before sign-in (invite, after the email code)
		r.Get("/auth/invite/{token}", s.getInvite)
		r.Post("/auth/invite/{token}", s.acceptInvite)
		r.Post("/auth/email/start", s.emailStart)
		r.Post("/auth/email/verify", s.emailVerify)
		r.Post("/auth/email/password", s.emailPassword)
		r.Get("/auth/impersonate/{token}", s.impersonateClaim) // admin impersonation handoff to another host (impersonate.go)
		r.Get("/auth/enter/{token}", s.enterClaim)             // super admin enters a tenant (enter.go)
		r.Post("/auth/passkey/start", s.passkeyLoginStart)     // passkey login (passkeys.go)
		r.Post("/auth/passkey/finish", s.passkeyLoginFinish)
		r.Post("/auth/demo/enter", s.demoEnter) // demo tenants: anonymous guest login
		// MCP server + OAuth 2.1 (family edition; mcp.go, oauth.go) – bearer tokens / public clients, CORS open
		r.Group(func(r chi.Router) {
			r.Use(oauthCORS)
			r.HandleFunc("/mcp", s.mcpEndpoint)
			r.Post("/oauth/register", s.oauthRegister)
			r.Post("/oauth/token", s.oauthToken)
			r.Post("/oauth/revoke", s.oauthRevoke)
			r.Options("/oauth/{endpoint}", func(w http.ResponseWriter, r *http.Request) {})
		})
		r.Get("/oauth/client", s.oauthClientInfo) // consent page: client name
		// lobby screen (lobby.go): authenticated by the lobby link's code only, read-only
		r.Get("/lobby/{slug}", s.lobby)
		r.Post("/lobby/{slug}/session", s.lobbySession) // code → HttpOnly cookie (the link's ?authcode= can leave the URL)
		r.Get("/lobby/{slug}/media/{loop}/{n}", s.lobbyMediaFile)
		r.Get("/lobby/{slug}/embed", s.lobbyEmbed)            // frame-ancestors for the dashboard page (web middleware)
		r.Get("/brand/{slug}/{version}/{file}", s.brandAsset) // company skin assets, public (brand.go)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth, visitorGuard, s.demoGuard) // visiting super admins: /me + /admin only (enter.go); demo limits (demo_guard.go)
			r.Get("/me", s.me)
			r.With(noImpersonation).Post("/oauth/authorize", s.oauthAuthorize) // consent decision (oauth.go)
			r.Post("/me/impersonation/end", s.endImpersonation)                // super admin "sudo" (impersonate.go)
			r.Get("/me/impersonator/photo", s.impersonatorPhoto)
			r.Get("/me/ai-connections", s.myAIConnections) // connected AI assistants (MCP)
			r.Delete("/me/ai-connections/{id}", s.deleteMyAIConnection)
			r.Put("/me/admin-mode", s.putAdminMode)                                                       // staff: admin mode on/off (admin_mode.go)
			r.Get("/me/admin-todos", s.myAdminTodos)                                                      // staff: open to-dos, also with admin mode off
			r.With(s.lookupLimit("clienterr", clientErrorsPerHour)).Post("/client-errors", s.clientError) // web app errors (errlog.go)
			r.Get("/me/referrals", s.myReferrals)
			r.Get("/me/knowledge", s.myKnowledge)
			r.Get("/me/report-messages", s.myReportMessages) // conversations on own question reports (report_messages.go)
			r.Post("/me/report-messages/{reportId}", s.myReportReply)
			r.Post("/me/report-messages/{reportId}/read", s.myReportRead)
			r.Get("/me/question-messages", s.myQuestionMessages) // moderation messages about own questions (question_messages.go)
			r.Post("/me/question-messages/{id}", s.myQuestionReply)
			r.Post("/me/question-messages/{id}/read", s.myQuestionRead)
			r.With(s.lookupLimit("people", lookupPeopleList)).Get("/people", s.peopleList)
			r.With(s.lookupLimit("profile", lookupProfile)).Get("/people/{id}", s.publicProfile)
			r.Get("/me/accounts", s.myAccounts)
			r.With(noImpersonation).Post("/me/switch", s.switchAccount)
			r.Get("/settings", s.getSettings)
			r.Put("/settings", s.putSettings)
			r.Get("/push/key", s.pushKey) // Web Push for chat messages (push.go)
			r.Get("/push/subscriptions", s.pushList)
			r.With(noImpersonation).Post("/push/subscriptions", s.pushSubscribe)
			r.Post("/push/unsubscribe", s.pushUnsubscribe)
			r.Delete("/push/subscriptions/{id}", s.pushDelete)
			r.Get("/media/audio/{file}", s.audioAsset)  // music/sounds (formerly public under /audio/)
			r.Get("/media/q/{id}/{n}", s.questionMedia) // images of served questions (handles instead of keys)
			r.Get("/media/*", s.media)
			r.Get("/about/sbom", s.sbom) // formerly public under /sbom.json
			r.Get("/about/privacy", s.privacy)
			r.With(s.requireUploader, s.uploadLimit).Post("/uploads", s.upload)
			r.With(s.requireUploader).Get("/uploads/source", s.uploadSource)     // image editor: original + state
			r.With(s.requireUploader).Get("/uploads/original", s.uploadOriginal) // of an edited question image
			r.Get("/me/profile", s.myProfile)
			r.Put("/me/profile", s.putMyProfile)
			r.Get("/me/profile/options", s.profileOptions)
			r.With(s.uploadLimit).Post("/me/photo", s.putMyPhoto)
			r.Delete("/me/photo", s.deleteMyPhoto)
			r.Get("/me/photo/original", s.photoOriginalHandler(s.myPhotoTarget)) // re-cropping (photo_crop.go)
			r.Get("/me/photo/crop", s.photoCropHandler(s.myPhotoTarget))
			r.Get("/me/photo/autocrop", s.photoAutoCropHandler(s.myPhotoTarget))
			r.With(s.uploadLimit).Put("/me/photo/crop", s.photoRecropHandler(s.myPhotoTarget))
			r.With(s.uploadLimit).Post("/photo/suggest-crop", s.suggestPhotoCrop) // upload dialog: crop around the face
			r.Get("/me/security", s.mySecurity)
			r.With(noImpersonation).Post("/me/totp/setup", s.myTOTPSetup)
			r.With(noImpersonation).Post("/me/totp/enable", s.myTOTPEnable)
			r.With(noImpersonation).Post("/me/totp/disable", s.myTOTPDisable)
			r.With(noImpersonation).Post("/me/password", s.myPassword)
			r.With(noImpersonation).Put("/me/password", s.myPassword)
			r.Post("/me/password/check", s.myPasswordCheck)                   // strength meter (login_levels.go)
			r.With(noImpersonation).Post("/me/reauth/start", s.myReauthStart) // email code → may set the first password / add passkeys
			r.With(noImpersonation).Post("/me/reauth/verify", s.myReauthVerify)
			r.With(noImpersonation).Post("/me/logout-everywhere", s.myLogoutEverywhere)
			r.With(noImpersonation).Post("/me/delete/start", s.myDeleteStart) // self-service account deletion (account_delete.go)
			r.With(noImpersonation).Post("/me/delete", s.myDelete)
			// passkeys (passkeys.go)
			r.With(noImpersonation).Get("/me/passkeys", s.myPasskeys)
			r.With(noImpersonation).Post("/me/passkeys/register/start", s.passkeyRegisterStart)
			r.With(noImpersonation).Post("/me/passkeys/register/finish", s.passkeyRegisterFinish)
			r.With(noImpersonation).Put("/me/passkeys/{id}", s.renamePasskey)
			r.With(noImpersonation).Delete("/me/passkeys/{id}", s.deletePasskey)

			r.Group(func(r chi.Router) {
				r.Use(s.notOnAdminHost, s.requirePlayer) // opted out or not activated → can't play
				r.Get("/me/referral", s.myReferral)
				r.With(s.playAsPlayer).Get("/game/next", s.gameNext) // playing switches admin mode off (admin_mode.go)
				r.Post("/game/shown", s.gameShown)
				r.Post("/game/answer", s.gameAnswer)
				r.Get("/game/instance/{id}", s.gameInstance)
				r.Post("/game/instance/{id}/report", s.gameReport) // report a question (reports.go)
				r.Post("/game/skip", s.gameSkip)
				r.Get("/game/qotd", s.qotd)
				// live 1:1 duel (duel.go); playing switches admin mode off like /game/next
				r.Get("/duel", s.duelGet)
				r.With(s.playAsPlayer).Post("/duel/queue", s.duelAct(s.duelJoin))
				r.Delete("/duel/queue", s.duelAct(s.duelLeave))
				r.With(s.playAsPlayer).Post("/duel/challenge", s.duelAct(s.duelChallenge))
				r.Get("/duel/history", s.duelHistory)
				r.With(s.playAsPlayer).Post("/duel/{id}/ready", s.duelAct(s.duelReady))
				r.Post("/duel/{id}/answer", s.duelAct(s.duelAnswer))
				r.Post("/duel/{id}/cancel", s.duelAct(s.duelCancel))
				r.Post("/duel/{id}/leave", s.duelAct(s.duelLeaveMatch))
				r.Get("/duel/{id}/media/{q}/{n}", s.duelMedia)
				r.With(s.playAsPlayer).Post("/game/qotd/start", s.qotdStart)
				r.With(s.lookupLimit("egg", eggWinsPerHour)).Post("/game/egg-win", s.gameEggWin)     // hidden org chart bonus (eggwin.go)
				r.With(s.lookupLimit("egg", eggWinsPerHour)).Post("/game/egg-board", s.gameEggBoard) // board meeting bonus (same limit group)
				r.Post("/questions", s.createQuestion)
				r.Put("/questions/{id}", s.updateQuestion)
				r.Post("/questions/translate", s.translatePreview)
				r.Post("/questions/overlap", s.questionOverlap)
				r.Post("/company-questions/suggest", s.suggestCompanyQuestion)
				r.Put("/company-questions/mine/{id}", s.updateMySuggestion) // family: the suggester edits (about_other.go)
				r.Post("/questions/detect-subject", s.detectSubject)        // family editors: about one person? (about_other.go)
				r.Get("/company-questions/options", s.companyEditorOptions)
				r.With(s.lookupLimit("search", lookupSearch)).Get("/company-questions/people", s.companyPeople)
				// chat (chat.go): family = everyone visible, company = duel opponents only; admins impersonating
				// someone can't read their private messages
				r.Route("/chat", func(r chi.Router) {
					r.Use(noImpersonation)
					r.Get("/", s.chatList)
					r.Post("/direct", s.chatDirect)
					r.With(s.lookupLimit("search", lookupSearch)).Get("/people", s.chatPeople)
					r.With(s.uploadLimit).Post("/upload", s.chatUpload)
					r.Get("/media/{messageId}", s.chatMedia)
					r.Get("/{id}", s.chatConversation)
					r.Get("/{id}", s.chatGet)
					r.Get("/{id}/messages", s.chatMessages)
					r.Post("/{id}/messages", s.chatSend)
					r.Post("/{id}/read", s.chatRead)
					r.Post("/{id}/delivered", s.chatDelivered)
					// group chats (chat_groups.go, family only)
					r.Post("/groups", s.chatGroupCreate)
					r.Get("/{id}/group", s.chatGroupInfo)
					r.Patch("/{id}/group", s.chatGroupUpdate)
					r.Get("/{id}/group/photo", s.chatGroupPhoto)
					r.With(s.uploadLimit).Put("/{id}/group/photo", s.chatGroupPhotoPut)
					r.Delete("/{id}/group/photo", s.chatGroupPhotoDelete)
					r.Post("/{id}/members", s.chatGroupAdd)
					r.Delete("/{id}/members/{userId}", s.chatGroupRemove)
					r.Put("/{id}/members/{userId}/role", s.chatGroupRole)
					r.Post("/{id}/leave", s.chatGroupLeave)
				})
			})
			r.Get("/company-questions/mine", s.myCompanySuggestions)
			r.Get("/me/questions-about-me", s.myQuestionsAboutMe) // family: questions others asked about me
			r.Post("/me/questions-about-me/{id}", s.decideQuestionAboutMe)

			r.With(s.notOnAdminHost).Get("/leaderboard", s.leaderboard)
			r.With(s.notOnAdminHost).Get("/leaderboard/departments", s.deptLeaderboard)
			r.With(s.notOnAdminHost).Get("/leaderboard/duels", s.duelLeaderboard) // "1:1" board (duels played / won)

			r.Get("/questions/mine", s.myQuestions)
			r.Get("/questions/eligibility", s.eligibility)
			r.Get("/questions/{id}", s.getOwnQuestion)
			r.Delete("/questions/{id}", s.deleteQuestion)
			r.With(s.lookupLimit("search", lookupSearch)).Get("/directory/users", s.directoryUsers)
			r.With(s.lookupLimit("search", lookupSearch)).Get("/directory/persons", s.directoryPersons) // family: question editor
			r.Get("/directory/departments", s.directoryDepartments)
			r.With(s.lookupLimit("random", lookupRandom)).Get("/directory/random", s.directoryRandom)
			r.With(s.lookupLimit("chart", lookupChart)).Get("/directory/chart", s.directoryChart) // org chart (orgchart.go)

			// family edition (family_handlers.go; 403 "edition" for company tenants)
			r.Route("/family", func(r chi.Router) {
				r.Use(s.notOnAdminHost)
				r.With(s.lookupLimit("people", lookupPeopleList)).Get("/persons", s.familyPersons)
				r.Post("/persons", s.createFamilyPerson)
				r.With(s.lookupLimit("profile", lookupProfile)).Get("/persons/{id}", s.familyPerson)
				r.Put("/persons/{id}", s.updateFamilyPerson)
				r.Delete("/persons/{id}", s.deleteFamilyPerson)
				r.With(s.uploadLimit).Put("/persons/{id}/photo", s.putFamilyPhoto)
				r.With(s.uploadLimit).Post("/persons/{id}/photo", s.putFamilyPhoto)
				r.Delete("/persons/{id}/photo", s.deleteFamilyPhoto)
				r.Get("/persons/{id}/photo/original", s.photoOriginalHandler(s.familyPhotoTarget(false)))
				r.Get("/persons/{id}/photo/crop", s.photoCropHandler(s.familyPhotoTarget(false)))
				r.Get("/persons/{id}/photo/autocrop", s.photoAutoCropHandler(s.familyPhotoTarget(false)))
				r.With(s.uploadLimit).Put("/persons/{id}/photo/crop", s.photoRecropHandler(s.familyPhotoTarget(false)))
				r.Post("/persons/{id}/confirm", s.confirmFamilyPerson)
				r.Post("/persons/{id}/claim", s.claimFamilyPerson)
				r.Post("/persons/{id}/invite", s.inviteFamilyPerson) // players invite relatives by email (family_invite.go)
				r.Get("/invitable", s.familyInvitable)
				r.Post("/persons/{id}/confirm-claim", s.confirmFamilyClaim) // pending claim (confirmClaims): creator or staff
				r.With(s.lookupLimit("claim", claimCandidatesPerHour)).Get("/claim-candidates", s.familyClaimCandidates)
				r.Get("/persons/{id}/kinship/{otherId}", s.familyKinship)
				r.Get("/persons/{id}/suggestions", s.familySuggestions) // "Stimmt?" relation guesses (family_suggestions.go)
				r.Get("/persons/{id}/sees", s.familyPersonSees)         // "Wen meiner Kontakte sieht …?" (family_sees.go)
				r.Post("/persons/{id}/suggestions/reject", s.rejectFamilySuggestion)
				r.Post("/persons/{id}/suggestions/accept", s.acceptFamilySuggestion)
				r.Post("/persons/{id}/residence-guess", s.residenceGuess) // family_residence.go
				r.Post("/persons/{id}/gender-answer", s.genderAnswer)     // family_gender.go
				r.Post("/persons/{id}/not-recorded", s.setFamilyNotRecorded)
				r.Delete("/persons/{id}/not-recorded/{aspect}", s.deleteFamilyNotRecorded)
				r.Put("/persons/{id}/complete", s.setFamilyComplete) // family_completeness.go
				r.Delete("/persons/{id}/complete", s.deleteFamilyComplete)
				r.Get("/relation-candidates", s.familyRelationCandidates)
				r.Post("/relations", s.createFamilyRelation)
				r.Put("/relations/{id}", s.updateFamilyRelation)
				r.Delete("/relations/{id}", s.deleteFamilyRelation)
				r.Post("/relations/{id}/confirm", s.confirmFamilyRelation)
				r.Post("/relations/{id}/dispute", s.disputeFamilyRelation)
				r.Get("/todos", s.familyTodos)
				r.Post("/todos/skip", s.skipFamilyTodo)
				r.Get("/options", s.familyOptions)
				r.Get("/tree", s.familyTree)
				r.Get("/export.zip", s.familyExportGEDCOM) // GEDCOM download of the visible persons (family_export.go)
				r.Get("/today", s.familyToday)             // anniversaries for the home page (family_today.go)
			})

			r.Get("/ws", s.ws)

			r.Route("/admin", func(r chi.Router) {
				r.Use(s.requireStaff, auditSource(store.AuditSrcAdmin))
				// Moderators: overview, question moderation, company questions, question reports and the family
				// moderation queue only
				r.Get("/overview", s.adminOverview)
				r.Get("/questions", s.adminQuestions)
				r.Get("/questions/{id}", s.adminQuestion)
				r.Get("/questions/{id}/edit", s.adminEditQuestion) // the player's editor for staff
				r.With(s.auditQuestionChange).Put("/questions/{id}", s.adminUpdateQuestion)
				r.With(s.auditQuestionChange).Delete("/questions/{id}", s.adminDeleteQuestion) // soft delete
				r.With(s.auditQuestionChange).Post("/questions/{id}/restore", s.adminRestoreQuestion)
				r.With(s.auditQuestionChange).Post("/questions/{id}/status", s.adminQuestionStatus)
				r.With(s.auditQuestionChange).Post("/questions/{id}/retry", s.adminQuestionRetry)
				r.Post("/questions/{id}/overlap-check", s.adminQuestionOverlapCheck)
				r.Get("/questions/{id}/messages", s.adminQuestionMessages) // thread with the creator (question_messages.go)
				r.With(s.auditQuestionChange).Post("/questions/{id}/messages", s.adminPostQuestionMessage)
				r.Get("/company-questions", s.adminCompanyQuestions)
				r.Get("/company-questions/options", s.adminCompanyEditorOptions)
				r.Get("/company-questions/people", s.adminCompanyPeople)
				r.Get("/company-questions/{id}", s.adminCompanyQuestion)
				r.With(s.auditQuestionChange).Post("/company-questions", s.adminCreateCompanyQuestion)
				r.With(s.auditQuestionChange).Put("/company-questions/{id}", s.adminUpdateCompanyQuestion)
				r.With(s.auditQuestionChange).Patch("/company-questions/{id}", s.adminPatchCompanyQuestion)
				r.With(s.auditQuestionChange).Delete("/company-questions/{id}", s.adminDeleteCompanyQuestion) // soft delete
				r.Post("/company-questions/{id}/restore", s.adminRestoreCompanyQuestion)
				r.Post("/company-questions/{id}/purge", s.adminPurgeCompanyQuestion)
				r.Get("/company-questions/converted", s.adminConvertedCompanyQuestions)
				r.Post("/company-questions/{id}/convert", s.adminConvertCompanyQuestion)     // family: → own question (audit inside)
				r.Post("/company-questions/{id}/reconvert", s.adminReconvertCompanyQuestion) // repair old conversions (audit inside)
				r.Get("/reports", s.adminReports)                                            // question reports: moderators + admins
				r.Post("/reports/resolve", s.adminResolveReports)
				r.Get("/reports/{reportId}/messages", s.adminReportMessages) // conversation with the reporter (report_messages.go)
				r.Post("/reports/{reportId}/messages", s.adminPostReportMessage)
				// family moderation queue (family tenants; family_moderation.go): moderators + admins
				r.Get("/family-moderation", s.adminFamilyModeration)
				r.With(auditModeration).Post("/family-moderation/approve-all", s.adminApproveAllFamily)
				r.Get("/family-moderation/rejected", s.adminFamilyRejections)
				r.With(auditModeration).Post("/family-moderation/rejected/{id}/restore", s.adminRestoreFamilyRejection)
				r.With(auditModeration).Post("/family-moderation/{type}/{id}/approve", s.adminModerateFamily(true))
				r.With(auditModeration).Post("/family-moderation/{type}/{id}/reject", s.adminModerateFamily(false))
				// gender review (company edition, gender.go): moderators + admins; only the gender override
				r.Get("/genders", s.staffGenders)
				r.Put("/users/{id}/gender", s.staffSetGender)
				r.Put("/users/{id}/age", s.staffSetAge)

				r.Group(func(r chi.Router) {
					r.Use(requireAdmin) // everything else: tenant_admin+
					r.Get("/tenants", s.adminTenants)
					r.Post("/tenants", s.adminCreateTenant)
					r.Put("/tenants/{id}", s.adminUpdateTenant)
					r.Post("/tenants/{id}/sync", s.adminSyncTenant)
					r.Post("/tenants/{id}/enter", s.adminEnterTenant)         // super admin: open the tenant on its host (enter.go)
					r.Post("/tenants/{id}/demo-data", s.adminDemoData)        // super admin, demo tenants
					r.Post("/tenants/{id}/demo-ai/reset", s.adminDemoAIReset) // super admin, demo tenants
					r.Get("/tenants/{id}/backup", s.adminBackupTenant)        // super admin: ZIP of all people/game data (tenant_transfer.go)
					r.Post("/tenants/{id}/restore", s.adminRestoreTenant)     // super admin: replace all data from such a ZIP
					r.Delete("/tenants/{id}", s.adminDeleteTenant)            // super admin: delete tenant incl. all data (typed confirmation)
					r.Get("/tenants/{id}/brand", s.adminGetBrand)             // super admin: company skin package (brand.go)
					r.With(s.uploadLimit).Put("/tenants/{id}/brand", s.adminPutBrand)
					r.Delete("/tenants/{id}/brand", s.adminDeleteBrand)
					r.Post("/tenants/{id}/invites", s.adminInvite)
					r.Get("/tenants/{id}/invites", s.adminInvitations)
					r.Get("/sso/info", s.ssoInfo)
					r.Post("/sso/resolve", s.ssoResolve)
					r.Put("/tenants/{id}/sso", s.ssoSave)
					r.Post("/tenants/{id}/sso/test", s.ssoTest)
					r.Get("/tenants/{id}/import-rules", s.importRulesGet)
					r.Put("/tenants/{id}/import-rules", s.importRulesPut)
					r.Post("/tenants/{id}/import/preview", s.importPreview)
					r.Post("/tenants/{id}/import/override", s.importOverride)
					r.Get("/tenants/{id}/import/groups", s.importGroups)
					r.Get("/tenants/{id}/userdata", s.adminUserData)
					r.Get("/tenants/{id}/userdata.xlsx", s.adminUserDataXLSX) // company: export incl. overrides (userdata_xlsx.go)
					r.Get("/tenants/{id}/userdata/template.xlsx", s.adminUserDataTemplate)
					r.With(s.uploadLimit).Post("/tenants/{id}/userdata/import", s.adminUserDataImport) // ?dryRun=1 = preview
					r.Get("/tenants/{id}/invite-link", s.adminGetInviteLink)
					r.Post("/tenants/{id}/invite-link", s.adminCreateInviteLink)
					r.Delete("/tenants/{id}/invite-link", s.adminDeleteInviteLink)
					r.Get("/tenants/{id}/lobby-link", s.adminGetLobbyLink) // lobby screen link (lobby.go)
					r.Post("/tenants/{id}/lobby-link", s.adminCreateLobbyLink)
					r.Delete("/tenants/{id}/lobby-link", s.adminDeleteLobbyLink)
					r.Put("/tenants/{id}/lobby-link/embed", s.adminPutLobbyEmbed) // iframe embedding (lobby_embed.go)
					r.Get("/users/{id}/overrides", s.adminUserOverrides)
					r.Put("/users/{id}/overrides", s.adminPutUserOverrides)
					r.With(s.uploadLimit).Post("/users/{id}/overrides/photo", s.adminPostOverridePhoto)
					r.Put("/users/{id}/overrides/photo", s.adminPutOverridePhoto)
					r.Get("/users", s.adminUsers)
					r.Post("/users", s.adminCreateUser)
					r.Post("/users/{id}/invite", s.adminInviteUser)
					r.Post("/users/{id}/invite-link", s.adminInviteLink) // copy the personal link instead of mailing it
					r.Patch("/users/{id}", s.adminPatchUser)
					r.Delete("/users/{id}", s.adminDeleteUser)        // soft delete (admin_delete.go)
					r.Post("/users/{id}/restore", s.adminRestoreUser) // undo a soft delete
					r.Post("/users/{id}/purge", s.adminPurgeUser)     // final purge of a soft-deleted account
					r.Put("/users/{id}/leaderboard", s.adminSetLeaderboardHidden)
					r.Get("/flags", s.adminFlags)
					r.Post("/flags/{id}/resolve", s.adminResolveFlag)
					r.Post("/users/{id}/reset-login", s.adminResetLogin)
					r.Post("/users/{id}/impersonate", s.adminImpersonate) // tenant admins + super admins (impersonate.go)
					r.Post("/users/{id}/send-reset", s.adminSendReset)
					r.Get("/users/{id}/profile", s.adminGetUserProfile)
					r.Put("/users/{id}/profile", s.adminPutUserProfile)
					r.Get("/profile-options", s.adminProfileOptions)
					r.With(s.uploadLimit).Post("/users/{id}/photo", s.adminPutUserPhoto)
					r.Delete("/users/{id}/photo", s.adminDeleteUserPhoto)
					r.Get("/users/{id}/photo/original", s.photoOriginalHandler(s.adminAnyUserPhotoTarget)) // also SSO tenants (Auto-Zuschnitt)
					r.Get("/users/{id}/photo/crop", s.photoCropHandler(s.adminUserPhotoTarget))
					r.Get("/users/{id}/photo/autocrop", s.photoAutoCropHandler(s.adminUserPhotoTarget))
					r.With(s.uploadLimit).Put("/users/{id}/photo/crop", s.photoRecropHandler(s.adminUserPhotoTarget))
					r.Get("/import/template.xlsx", s.importTemplate)
					r.Post("/import/xlsx", s.importXLSX)
					// family edition admin (no points, full rights; ?tenant= for super admins)
					r.Get("/family/persons", s.adminFamilyPersons)
					r.Post("/family/persons", s.adminCreateFamilyPerson)
					r.Get("/family/persons/{id}", s.adminFamilyPerson)
					r.Get("/family/persons/{id}/audit", s.adminFamilyAudit) // per-person change history (family_audit.go)
					r.Put("/family/persons/{id}", s.adminUpdateFamilyPerson)
					r.Delete("/family/persons/{id}", s.adminDeleteFamilyPerson) // soft delete
					r.Get("/family/deleted", s.adminDeletedFamilyPersons)
					r.Post("/family/persons/{id}/restore", s.adminRestoreFamilyPerson)
					r.Post("/family/persons/{id}/purge", s.adminPurgeFamilyPerson)
					r.With(s.uploadLimit).Put("/family/persons/{id}/photo", s.adminPutFamilyPhoto)
					r.With(s.uploadLimit).Post("/family/persons/{id}/photo", s.adminPutFamilyPhoto)
					r.Delete("/family/persons/{id}/photo", s.adminDeleteFamilyPhoto)
					r.Get("/family/persons/{id}/photo/original", s.photoOriginalHandler(s.familyPhotoTarget(true)))
					r.Get("/family/persons/{id}/photo/crop", s.photoCropHandler(s.familyPhotoTarget(true)))
					r.Get("/family/persons/{id}/photo/autocrop", s.photoAutoCropHandler(s.familyPhotoTarget(true)))
					r.With(s.uploadLimit).Put("/family/persons/{id}/photo/crop", s.photoRecropHandler(s.familyPhotoTarget(true)))
					r.Post("/family/persons/{id}/link", s.adminLinkFamilyPerson)
					r.Post("/family/persons/{id}/merge", s.adminMergeFamilyPerson)
					r.Get("/family/relation-candidates", s.adminFamilyRelationCandidates)
					r.Post("/family/relations", s.adminCreateFamilyRelation)
					r.Put("/family/relations/{id}", s.adminUpdateFamilyRelation)
					r.Delete("/family/relations/{id}", s.adminDeleteFamilyRelation)
					r.Get("/family/visibility/{id}", s.adminFamilyVisibility) // visibility filter test (who a person sees)
					r.Delete("/family/anchors/{id}", s.adminSetFamilyAnchor(true))
					r.Post("/family/anchors/{id}/restore", s.adminSetFamilyAnchor(false))
					r.Get("/autogen", s.adminAutogen)
					r.Post("/autogen/toggle", s.adminAutogenToggle)
					r.Get("/autogen/overview", s.adminAutogenOverview)
					r.Get("/specials", s.adminSpecials)
					r.Post("/specials", s.adminCreateSpecial)
					r.Post("/specials/preview", s.adminPreviewSpecial)
					r.Post("/specials/generate", s.adminGenerateSpecials)
					r.Patch("/specials/{sid}", s.adminPatchSpecial)
					r.Delete("/specials/{sid}", s.adminDeleteSpecial)
					r.Get("/ai", s.adminGetAI)
					r.Put("/ai", s.adminPutAI)
					r.Post("/ai/test", s.adminTestAI)
					r.Get("/face-match", s.adminFaceMatch) // Gesichts-Match status + progress (gender.go)
					r.Get("/autocrop", s.adminGetAutoCrop) // admin page "Auto-Zuschnitt" (autocrop_admin.go)
					r.Put("/autocrop", s.adminPutAutoCrop)
					r.Get("/autocrop/face/{kind}/{id}", s.adminAutoCropFace)
					r.Post("/autocrop/apply", s.adminApplyAutoCrop) // max. AutoCropApplyMax photos per request
					r.Get("/game-settings", s.adminGetGameSettings)
					r.Put("/game-settings", s.adminPutGameSettings)
					r.Get("/appearance", s.adminGetAppearance)
					r.Put("/appearance", s.adminPutAppearance)
					r.Get("/privacy", s.adminGetPrivacy)
					r.Put("/privacy", s.adminPutPrivacy)
					r.Post("/privacy/translate", s.adminTranslatePrivacy)
					r.Get("/smtp", s.adminGetSMTP)
					r.Put("/smtp", s.adminPutSMTP)
					r.Post("/smtp/test", s.adminTestSMTP)
					r.Post("/lifecycle/run", s.adminRunLifecycle)
					// log viewer (admin_logs.go): super admin only
					r.Get("/logs", s.adminLogs)
					r.Get("/logs/facets", s.adminLogFacets)
					r.Get("/logs/groups", s.adminLogGroups)
				})
			})
		})
	})
	r.With(s.requireAuth).Get("/ws", s.ws)
	s.root = r // in-process dispatch of MCP tool calls (mcp.go)
	return r
}

// ---- Helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ve game.ValidationError
	var ao game.AutoOverlapError
	var qr game.QuestionsRequiredError
	var tf game.TooFewPeopleError
	var dl game.DailyLimitError
	var pl plans.LimitError
	var he httpErr
	switch {
	case errors.As(err, &pl):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "plan_limit", "limit": pl.Limit, "max": pl.Max})
	case errors.As(err, &dl):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "daily_limit", "limit": dl.Usage.Limit, "used": dl.Usage.Used,
			"hours": dl.Usage.Hours, "resetAt": dl.Usage.ResetAt})
	case errors.As(err, &qr):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "questions_required", "gate": qr.Gate})
	case errors.As(err, &tf):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "too_few_people", "have": tf.Have, "need": tf.Need})
	case errors.Is(err, context.Canceled):
		w.WriteHeader(499) // client aborted – not a server error
	case errors.As(err, &ve):
		writeErr(w, http.StatusBadRequest, ve.Code)
	case errors.As(err, &ao): // own question duplicates an automatic question type (structured notice for the editor)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "auto_overlap", "overlap": ao.Overlap})
	case errors.As(err, &he):
		writeJSON(w, he.status, he.body())
	case errors.Is(err, store.ErrNotDeleted):
		writeErr(w, http.StatusConflict, "not_deleted")
	case errors.Is(err, game.ErrQuestionConverted): // converted family question: never reactivated or edited
		writeErr(w, http.StatusConflict, "question_converted")
	case errors.Is(err, game.ErrSubjectRejected): // the subject rejected the "about someone else" question
		writeErr(w, http.StatusConflict, "subject_rejected")
	case errors.Is(err, game.ErrNotFamily):
		writeErr(w, http.StatusForbidden, "edition")
	case errors.Is(err, store.ErrDuplicatePerson):
		writeErr(w, http.StatusConflict, "duplicate_person")
	case errors.Is(err, store.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		writeErr(w, http.StatusNotFound, "not_found")
	case errors.Is(err, game.ErrFamilyViewTooSmall): // visibility filter leaves no question for the player
		writeErr(w, http.StatusConflict, "family_view_too_small")
	case errors.Is(err, game.ErrNoQuestion):
		writeErr(w, http.StatusNotFound, "no_question")
	case errors.Is(err, game.ErrAlreadyAnswered):
		writeErr(w, http.StatusConflict, "already_answered")
	case errors.Is(err, game.ErrExpired):
		writeErr(w, http.StatusGone, "expired")
	default:
		slog.ErrorContext(r.Context(), "request failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal")
	}
}

func queryInt(r *http.Request, key string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(key)); err == nil {
		return v
	}
	return def
}

// slowRequest: slower requests are logged as warnings (load tests, operations).
const slowRequest = 500 * time.Millisecond

// logContext stores the request's log data (logs.RequestInfo) in the context; requireAuth and the login handlers
// add tenant and user. Records logged with the *Context slog variants carry it into system_logs.
func logContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ri := &logs.RequestInfo{IP: clientIP(r), Method: r.Method, Path: r.URL.Path, RequestID: middleware.GetReqID(r.Context())}
		next.ServeHTTP(w, r.WithContext(logs.WithRequest(r.Context(), ri)))
	})
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		var body capped // error bodies: the {"error": code} for the log
		ww.Tee(&body)
		defer func() {
			// after the handler (also on panics, which Recoverer turns into 500 further in)
			ctx := r.Context()
			d := time.Since(start)
			switch {
			case ww.Status() >= 500 && ww.Status() != http.StatusServiceUnavailable && !logs.FromContext(ctx).ErrorLogged():
				slog.ErrorContext(ctx, "server error", "status", ww.Status(), "dur", d)
			case ww.Status() >= 400 && ww.Status() < 500:
				logClientError(r, ww.Status(), errorCode(body.Bytes()), d)
			case d > slowRequest && !strings.HasSuffix(r.URL.Path, "/ws"):
				slog.WarnContext(ctx, "slow request", "status", ww.Status(), "dur", d)
			case !strings.HasPrefix(r.URL.Path, "/api/media/"):
				slog.DebugContext(ctx, "http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "dur", d)
			}
		}()
		next.ServeHTTP(ww, r)
	})
}

// securityHeaders: API responses are never embeddable/executable; JSON is not cached
// (media handlers override Cache-Control with "private, max-age").
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// csrf protects state-changing requests (everything except GET/HEAD/OPTIONS):
//   - Browsers send Sec-Fetch-Site: only "same-origin" and "none" (direct navigation) are allowed.
//   - Older browsers without Sec-Fetch-Site: Origin must be PUBLIC_URL (subdomain mode: <base> or <label>.<base>).
//   - Without either header (curl, Playwright API requests, cmd/bench) → no browser, no CSRF risk.
//
// Bodies must be JSON or multipart (no "simple requests" via text/plain forms).
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if csrfExempt(r.URL.Path) { // bearer-token/OAuth endpoints without cookies (oauth.go)
			next.ServeHTTP(w, r)
			return
		}
		site, origin := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin")
		switch {
		case site == "same-origin" || site == "none":
		case site != "":
			writeErr(w, http.StatusForbidden, "csrf")
			return
		case origin != "" && !s.allowedOrigin(origin):
			writeErr(w, http.StatusForbidden, "csrf")
			return
		}
		if r.ContentLength != 0 { // -1 = unknown (chunked) counts as body
			ct := strings.ToLower(r.Header.Get("Content-Type"))
			if !strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "multipart/form-data") {
				writeErr(w, http.StatusUnsupportedMediaType, "unsupported_content_type")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowedOrigin(origin string) bool {
	if strings.EqualFold(strings.TrimRight(origin, "/"), s.Cfg.PublicURL) {
		return true
	}
	if s.subdomainMode() && s.subdomainOrigin(origin) {
		return true
	}
	if s.Cfg.DevAuth { // local development: any localhost port
		for _, p := range []string{"http://localhost:", "http://127.0.0.1:"} {
			if strings.HasPrefix(origin, p) {
				return true
			}
		}
	}
	return false
}

// Rate limit (fixed window per minute, images excluded): per session, so many players behind
// the same office IP don't slow each other down; per IP only a generous cap against abuse
// (e.g. with constantly new cookies). Login endpoints also have their own, stricter limits.
const (
	rateLimitSession = 300
	rateLimitIP      = 6000
)

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/media/") || s.loadtestAuth(r) { // load test: all clients from one IP
			next.ServeHTTP(w, r)
			return
		}
		minute := time.Now().Format("200601021504")
		over := func(key string, max int64) bool {
			n, err := s.RDB.Incr(r.Context(), key).Result()
			if err == nil && n == 1 {
				s.RDB.Expire(r.Context(), key, time.Minute)
			}
			return err == nil && n > max
		}
		limited := over("rl:ip:"+r.RemoteAddr+":"+minute, rateLimitIP)
		if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
			sum := sha256.Sum256([]byte(c.Value)) // token not in plain text as Redis key
			limited = over("rl:s:"+hex.EncodeToString(sum[:12])+":"+minute, rateLimitSession) || limited
		}
		if limited {
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type tenantCtxKey struct{}

func tenantFrom(ctx context.Context) store.Tenant {
	t, _ := ctx.Value(tenantCtxKey{}).(store.Tenant)
	return t
}

func principal(r *http.Request) auth.Principal {
	p, _ := auth.FromContext(r.Context())
	return p
}

func (s *Server) tenant(ctx context.Context, id uuid.UUID) (store.Tenant, error) {
	s.tenantMu.Lock()
	e, ok := s.tenantCache[id]
	s.tenantMu.Unlock()
	if ok && time.Since(e.loaded) < 30*time.Second {
		return e.t, nil
	}
	t, err := store.GetTenant(ctx, s.DB.Sys, id)
	if err != nil {
		return t, err
	}
	s.tenantMu.Lock()
	s.tenantCache[id] = tenantEntry{t: t, loaded: time.Now()}
	s.tenantMu.Unlock()
	return t, nil
}

func (s *Server) invalidateTenant(id uuid.UUID) {
	s.tenantMu.Lock()
	delete(s.tenantCache, id)
	clear(s.slugCache) // slug may have changed
	s.tenantMu.Unlock()
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.Sessions.Load(r.Context(), r)
		ip, internal := r.Context().Value(internalPrincipalKey{}).(auth.Principal)
		if internal { // in-process call of the MCP server (mcp.go): the bearer token's user, no cookie
			p, err = ip, nil
		}
		if err != nil || !s.sessionAllowedOnHost(r, p) { // subdomain mode: foreign tenant / landing host = not logged in
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		p = effectivePrincipal(p) // session elevation to super_admin (elevation.go)
		if !internal && p.AuthLevel == auth.LevelLong && adminPrincipal(p) &&
			time.Since(time.Unix(p.LoginAt, 0)) > auth.MaxSessionAge {
			// promoted to admin during a long session: admin sessions keep the standard absolute lifetime
			s.Sessions.Destroy(r.Context(), w, r)
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if p.RenewCookie && !internal { // long sessions: the browser's cookie slides too (auth.Sessions.Load)
			s.Sessions.RenewCookie(w, r, p)
		}
		active, err := s.accountActive(r.Context(), p)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !active { // disabled (sync, import, admin) → end all of the person's sessions
			s.Sessions.DestroyUser(r.Context(), p.UserID)
			s.Sessions.Destroy(r.Context(), w, r)
			writeErr(w, http.StatusUnauthorized, "account_disabled")
			return
		}
		t, err := s.tenant(r.Context(), p.TenantID)
		if err != nil || loginBlocked(t, p.Role) {
			writeErr(w, http.StatusForbidden, "tenant_inactive")
			return
		}
		// Write last_active_at at most every 5 minutes (for lifecycle rules)
		if p.Visitor != nil { // visiting super admin: no account in this tenant (enter.go)
		} else if ok, _ := s.RDB.SetNX(r.Context(), "active:"+p.UserID.String(), 1, 5*time.Minute).Result(); ok {
			_ = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error { return store.TouchActive(r.Context(), tx, p.UserID) })
		}
		logs.FromContext(r.Context()).SetTenant(t.ID, t.Slug)
		logs.FromContext(r.Context()).SetUser(p.UserID)
		if internal { // MCP calls: staff act as players unless the connection's own admin mode is on (mcp_admin.go)
			if store.IsStaffRole(p.Role) {
				p.RealRole = p.Role
				if !p.Elevated {
					p.Role = store.RolePlayer
				}
			} else {
				p.Elevated = false
			}
		} else {
			p = s.applyAdminMode(r.Context(), p) // staff without admin mode act as players (admin_mode.go)
		}
		ctx := auth.WithPrincipal(r.Context(), p)
		ctx = context.WithValue(ctx, tenantCtxKey{}, t)
		ctx = withAuditActor(ctx, p, internal) // family audit log (family_audit.go)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// accountActive checks account_enabled (result cached 30 s per person, positive answers only).
func (s *Server) accountActive(ctx context.Context, p auth.Principal) (bool, error) {
	s.userMu.Lock()
	at, ok := s.activeCache[p.UserID]
	s.userMu.Unlock()
	if ok && time.Since(at) < 30*time.Second {
		return true, nil
	}
	var enabled bool
	err := s.DB.InTenant(ctx, p.AccountTenantID(), func(tx pgx.Tx) error { // visitors: the home account
		var e error
		enabled, e = store.AccountEnabled(ctx, tx, p.UserID)
		return e
	})
	if err != nil {
		return false, err
	}
	s.userMu.Lock()
	if s.activeCache == nil {
		s.activeCache = map[uuid.UUID]time.Time{}
	}
	if enabled {
		s.activeCache[p.UserID] = time.Now()
	} else {
		delete(s.activeCache, p.UserID)
	}
	s.userMu.Unlock()
	return enabled, nil
}

// requirePlayer: whoever is opted out (by themselves or by an admin) doesn't play; employees only
// after activation (login in status "active" or invite). Role fresh from the DB.
func (s *Server) requirePlayer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		var out bool
		var role string
		err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
			var e error
			out, role, e = store.PlayStatus(r.Context(), tx, p.UserID)
			return e
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if out {
			writeErr(w, http.StatusForbidden, "opted_out")
			return
		}
		if !store.CanPlay(role) && !p.IsSuperAdmin() {
			writeErr(w, http.StatusForbidden, "not_released")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireUploader: question images may be uploaded by players (like requirePlayer), moderators and admins –
// moderators/admins even when opted out (images for company questions).
func (s *Server) requireUploader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		var out bool
		var role string
		err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
			var e error
			out, role, e = store.PlayStatus(r.Context(), tx, p.UserID)
			return e
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !store.IsStaffRole(role) && !p.IsSuperAdmin() && (out || !store.CanPlay(role)) {
			writeErr(w, http.StatusForbidden, "not_released")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// uploadLimit: max. 30 image uploads per person in 10 minutes (decoding/scaling costs CPU/RAM); every upload route
// goes through it (demo tenants: size cap, demo_guard.go).
func (s *Server) uploadLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.limit(r.Context(), "upl:"+principal(r).UserID.String(), 30, 10*time.Minute) {
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		if !s.demoUploadCheck(w, r) { // demo tenants: max. DemoUploadMaxBytes per file (demo_guard.go)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Directory lookups (against bots that look things up live in the directory during the game): per person and
// hour, generous enough that humans never notice. Admins are exempt (maintenance, company questions), as are
// requests with a load test token.
const (
	lookupProfile    = 120 // GET /people/{id}
	lookupPeopleList = 60  // GET /people?department=|location=
	lookupSearch     = 240 // people search (autocomplete, one request per typing pause): /directory/users, /company-questions/people
	lookupRandom     = 120 // GET /directory/random (preview in the question editor)
)

// lookupLimit: fixed-window limit per person and hour for directory endpoints → 429 rate_limited.
func (s *Server) lookupLimit(name string, max int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := principal(r)
			if !store.IsAdminRole(p.Role) && !p.IsSuperAdmin() && !s.loadtestAuth(r) && // load test: accounts share sessions
				s.limit(r.Context(), "lk:"+name+":"+p.UserID.String(), max, time.Hour) {
				writeErr(w, http.StatusTooManyRequests, "rate_limited")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// minSearchLen: people search only from 2 characters (no scraping of the directory with empty/1-character searches).
const minSearchLen = 2

func searchTooShort(q string) bool { return len([]rune(strings.TrimSpace(q))) < minSearchLen }

// requireStaff: admin area for moderators and admins; checks the role fresh from the DB (role changes apply
// immediately). Routes beyond moderation additionally use requireAdmin.
func (s *Server) requireStaff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		if !p.Elevated && store.IsStaffRole(p.RealRole) { // staff, but admin mode is off (admin_mode.go)
			writeErr(w, http.StatusForbidden, "admin_mode_off")
			return
		}
		if p.Visitor != nil { // visiting super admin (enter.go): no account in this tenant, requireAuth checked the home one
			p.Role = store.RoleSuperAdmin
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
			return
		}
		var u store.User
		err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
			var e error
			u, e = store.GetUser(r.Context(), tx, p.UserID)
			return e
		})
		if err != nil || (!store.IsStaffRole(u.Role) && !p.SuperAdmin) {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		p.Role = u.Role
		if p.SuperAdmin { // elevated session (elevation.go): the DB role doesn't matter
			p.Role = store.RoleSuperAdmin
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

// requireAdmin: tenant_admin or super_admin (after requireStaff, which refreshed the role in the principal).
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !store.IsAdminRole(principal(r).Role) {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminTenantID: super admins may manage any tenant via ?tenant=<id>.
func adminTenantID(r *http.Request) (uuid.UUID, bool) {
	p := principal(r)
	if q := r.URL.Query().Get("tenant"); q != "" {
		id, err := uuid.Parse(q)
		if err != nil {
			return uuid.Nil, false
		}
		if id != p.TenantID && !p.IsSuperAdmin() {
			return uuid.Nil, false
		}
		return id, true
	}
	return p.TenantID, true
}

func (s *Server) roleFor(email, current string) string {
	if slices.Contains(s.Cfg.SuperAdmins, strings.ToLower(email)) {
		return "super_admin"
	}
	return current
}

func realtimeEvent(typ string, data any) realtime.Event { return realtime.Event{Type: typ, Data: data} }
