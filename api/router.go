package api

import (
	"database/sql"
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/rodfileto/trackid/ask"
	"github.com/rodfileto/trackid/assist"
	"github.com/rodfileto/trackid/auth"
	"github.com/rodfileto/trackid/cases"
	"github.com/rodfileto/trackid/fingerprint"
	"github.com/rodfileto/trackid/geocode"
	"github.com/rodfileto/trackid/realtime"
	"github.com/rodfileto/trackid/reports"
	"github.com/rodfileto/trackid/storage"
	"github.com/rodfileto/trackid/teams"
	"github.com/rodfileto/trackid/video"
)

// Dependencies are the integrations NewRouter wires into the API.
// Any field may be nil/zero when its integration isn't configured; every
// handler that depends on one already treats a nil dependency as "not
// configured" (503) rather than panicking.
type Dependencies struct {
	DB          *sql.DB
	JWTSecret   string
	EmailDomain string
	Storage     *storage.Client
	// Queue enqueues background jobs (see the embedding package). A nil Queue
	// means the request path that would enqueue one just logs and moves on --
	// see cases.SaveCodificationImage.
	Queue *asynq.Client
	// Hub pushes live updates to browsers (docs/realtime-plan.md). Nil means realtime/ticket and
	// realtime return 503; notifications can still be listed.
	Hub *realtime.Hub
	// FaceVision backs face detection on evidence images and machine face
	// comparison. Nil means detect-faces returns 503, and comparisons only
	// work between codifications that already have stored embeddings.
	FaceVision cases.FaceVision
	// Fingerprint scores the image lab's renders with SourceAFIS. Nil means the lab renders but
	// does not compare.
	Fingerprint *fingerprint.Client
	// Geocoder backs the occurrence form's address search and map-click addresses. Nil means
	// those endpoints return 503; occurrences can still be placed on the map.
	Geocoder geocode.Geocoder
	// ReportRenderer renders an issued report's PDF (reports.CLIRenderer over WORDCRAFT_CLI). Nil
	// means issuing returns 503; drafts still work.
	ReportRenderer reports.Renderer
	// WordcraftWebDir is WordCraft's web build, served at /wordcraft/ so the report editor runs on
	// the app's own origin (its postMessage bridge only talks to a same-origin parent). Empty
	// serves nothing there.
	WordcraftWebDir string
	// AssistDrafter drafts a registration from uploaded files (assist package); nil means the
	// assist lab's draft endpoint returns 503, while extraction still works.
	AssistDrafter assist.Drafter
	// VideoLab processes the video lab's videos (video.Lab); nil serves a lab without a
	// tracker, whose uploads answer 503.
	VideoLab *video.Lab
	// AssistModel is the model name behind AssistDrafter, shown by the assist lab's info endpoint.
	AssistModel string
	// AssistOCR reads images and scanned PDFs for a draft (llm.OCR); nil reads them as having no text.
	AssistOCR assist.Reader
	// AskModel answers the AI mode's questions (ask package); nil means questions return 503.
	AskModel *ask.Model
	// Teams tells users of their notifications in Microsoft Teams (teams package). Nil means Teams is off: the
	// webhook routes report it unavailable or answer 503.
	Teams *teams.Service
	// TrustedProxies are the addresses and CIDR ranges whose X-Forwarded-For gives a client's
	// address (config.Config.TrustedProxies). Empty trusts none, rather than gin's default of all.
	TrustedProxies []string
	// ClientConfig is the frontend's runtime configuration, served at /api/config.
	ClientConfig ClientConfig
	// Register is an optional hook called after the core routes are registered.
	// It receives the engine and the authenticated route group (mounted under
	// /api) so integrations can attach their own routes. May be nil.
	Register func(engine *gin.Engine, protected *gin.RouterGroup)
}

func NewRouter(deps Dependencies) *gin.Engine {
	router := gin.New()
	if err := router.SetTrustedProxies(deps.TrustedProxies); err != nil {
		// config.Load checks the list, so this is a caller passing its own.
		panic(fmt.Sprintf("api: trusted proxies: %v", err))
	}
	router.Use(gin.Recovery(), limitBody())
	router.GET("/health", healthHandler)
	router.GET("/ready", ReadyHandler(deps))
	router.GET("/health/db", DatabaseHealthHandler(deps.DB))
	if deps.WordcraftWebDir != "" {
		router.Static("/wordcraft", deps.WordcraftWebDir)
	}

	api := router.Group("/api")
	authRepository := auth.NewRepository(deps.DB)
	// There is no public sign-up: the first SUPER_ADMIN comes from cmd/create-superuser and
	// admins create every other account.
	api.POST("/auth/login", LoginHandler(authRepository, deps.JWTSecret))
	// Read by the frontend before it renders, signed in or not.
	api.GET("/config", ConfigHandler(deps.ClientConfig))
	// Outside protected: browsers can't send Authorization on a WebSocket, so a ticket from
	// realtime/ticket proves who is connecting.
	api.GET("/realtime", RealtimeHandler(deps.Hub, authRepository))

	protected := api.Group("/")
	protected.Use(Middleware(deps.JWTSecret), ActiveUser(authRepository))
	protected.GET("me", MeHandler())
	protected.PATCH("me", UpdateMeHandler(authRepository))
	protected.PUT("me/password", ChangeMyPasswordHandler(authRepository))
	protected.PUT("me/avatar", SetMyAvatarHandler(authRepository))
	protected.DELETE("me/avatar", RemoveMyAvatarHandler(authRepository))
	protected.GET("users/:userId/avatar", UserAvatarHandler(authRepository))
	protected.GET("me/analyses", MyAnalysesHandler(deps.DB))
	protected.POST("realtime/ticket", RealtimeTicketHandler(deps.Hub))
	protected.GET("notifications", ListNotificationsHandler(deps.DB))
	protected.PUT("notifications/read-all", MarkAllNotificationsReadHandler(deps.DB, deps.Hub))
	protected.PUT("notifications/:notificationId/read", MarkNotificationReadHandler(deps.DB, deps.Hub))
	protected.GET("me/teams-webhook", GetTeamsWebhookHandler(deps.Teams))
	protected.PUT("me/teams-webhook", SetTeamsWebhookHandler(deps.Teams))
	protected.DELETE("me/teams-webhook", ClearTeamsWebhookHandler(deps.Teams))
	protected.POST("me/teams-webhook/test", TestTeamsWebhookHandler(deps.Teams))
	// The home page's illustration, anonymous: every signed-in user sees it.
	protected.GET("overview/graph", OverviewGraphHandler(deps.DB))

	// Account management only (docs/access-profiles-plan.md): an admin sees no case or person
	// content unless they also hold a capability.
	admin := protected.Group("admin")
	admin.Use(RequireAdmin())
	admin.GET("users", ListUsersHandler(authRepository))
	admin.POST("users", CreateUserHandler(authRepository, deps.EmailDomain))
	admin.PATCH("users/:userId", UpdateUserAccessHandler(authRepository))
	admin.PUT("users/:userId/details", UpdateUserProfileHandler(authRepository))
	admin.PUT("users/:userId/password", SetUserPasswordHandler(authRepository))
	// Organizations, units and who works where (docs/organizations-plan.md): every admin manages units and
	// assignments; only a SUPER_ADMIN, organizations.
	admin.GET("organizations", ListOrganizationsHandler(deps.DB))
	admin.POST("organizations", RequireSuperAdmin(), CreateOrganizationHandler(deps.DB))
	admin.PUT("organizations/:organizationId", RequireSuperAdmin(), UpdateOrganizationHandler(deps.DB))
	admin.DELETE("organizations/:organizationId", RequireSuperAdmin(), DeleteOrganizationHandler(deps.DB))
	admin.GET("units", ListUnitsHandler(deps.DB))
	admin.POST("units", CreateUnitHandler(deps.DB))
	admin.PUT("units/:unitId", UpdateUnitHandler(deps.DB))
	admin.DELETE("units/:unitId", DeleteUnitHandler(deps.DB))
	admin.GET("unit-assignments", ListUnitAssignmentsHandler(deps.DB))
	admin.POST("unit-assignments", CreateUnitAssignmentHandler(deps.DB))
	admin.PUT("unit-assignments/:assignmentId", UpdateUnitAssignmentHandler(deps.DB))
	admin.DELETE("unit-assignments/:assignmentId", DeleteUnitAssignmentHandler(deps.DB))
	// Coordination: handing out the work and opening comparisons. The paths keep their old
	// admin/ prefix; the guard is the coordinator capability.
	coordination := protected.Group("admin")
	coordination.Use(RequireCoordinator(deps.DB))
	coordination.GET("distribution", DistributionStatusHandler(deps.DB))
	coordination.POST("distribution", DistributeHandler(deps.DB))
	coordination.POST("cases/:caseId/analyses", OpenAnalysisHandler(deps.DB))
	coordination.POST("cases/:caseId/analyses/:analysisId/pairs", AddPairsHandler(deps.DB))
	coordination.PUT("analyses/:analysisId/assignment", AssignAnalysisHandler(deps.DB))
	coordination.GET("analyses/:analysisId/prior-deciders", PriorDecidersHandler(deps.DB))
	coordination.GET("requests", ListRequestsHandler(deps.DB))
	coordination.POST("requests", RegisterRequestHandler(deps.DB))
	coordination.POST("cases/:caseId/requests", CreateCaseRequestHandler(deps.DB))
	coordination.POST("cases/:caseId/requests/:requestId/files", AttachRequestFilesHandler(deps.DB))
	coordination.POST("cases/:caseId/requests/:requestId/material", ReceiveMaterialHandler(deps.DB, deps.Storage, deps.Queue))
	coordination.POST("cases/:caseId/requests/:requestId/document", ReceiveRequestDocumentHandler(deps.DB, deps.Storage))
	// Scene collections, vestiges and seals (docs/scene-collection-plan.md): the coordinator's routes,
	// which need no analysis of the case; whoever works the case has the same under cases/:caseId.
	coordination.GET("collections/awaiting", ListAwaitingCollectionsHandler(deps.DB))
	coordination.POST("cases/:caseId/collections/:collectionId/material", ReceiveCollectionMaterialHandler(deps.DB, deps.Storage, deps.Queue))
	coordination.POST("cases/:caseId/vestiges", AddVestigeHandler(deps.DB))
	coordination.POST("cases/:caseId/vestiges/:vestigeId/seals", ResealHandler(deps.DB))
	coordination.POST("cases/:caseId/vestiges/:vestigeId/seals/break", BreakSealHandler(deps.DB))
	coordination.PUT("cases/:caseId/report-mode", SetReportModeHandler(deps.DB))
	// The image lab: fingerprint processing tried on any image, nothing stored
	// (docs/fingerprint-image-processing-plan.md). The labs are for those holding a capability (RequireProfile).
	labs := protected.Group("")
	labs.Use(RequireProfile())
	lab := NewImageLab(deps.Fingerprint)
	labs.GET("imageproc", lab.InfoHandler())
	labs.POST("imageproc/sources", lab.UploadHandler())
	labs.POST("imageproc/estimate", lab.EstimateHandler())
	labs.POST("imageproc/render", lab.RenderHandler())
	labs.POST("imageproc/compare", lab.CompareHandler())
	// The face lab: a one-to-one facial comparison after FISWG on any two images, nothing stored
	// (docs/facial-comparison-tool-plan.md).
	faceLab := NewFaceLab(deps.FaceVision)
	labs.GET("facelab", faceLab.FaceInfoHandler())
	labs.POST("facelab/sources", faceLab.FaceUploadHandler())
	labs.GET("facelab/sources/:id", faceLab.FaceSourceHandler())
	labs.POST("facelab/render", faceLab.FaceRenderHandler())
	labs.POST("facelab/quality", faceLab.FaceQualityHandler())
	labs.POST("facelab/align", faceLab.FaceAlignHandler())
	labs.POST("facelab/check", faceLab.FaceCheckHandler())
	labs.POST("facelab/sheet", faceLab.FaceSheetHandler())
	// The video lab: faces in any video, grouped by person, nothing stored
	videoLab := NewVideoLab(deps.VideoLab)
	if deps.VideoLab == nil {
		videoLab = NewVideoLab(video.NewLab(nil))
	}
	labs.GET("videolab", videoLab.InfoHandler())
	labs.POST("videolab/jobs", videoLab.UploadHandler())
	labs.GET("videolab/jobs/:id", videoLab.JobHandler())
	labs.DELETE("videolab/jobs/:id", videoLab.DeleteHandler())
	labs.GET("videolab/jobs/:id/frame", videoLab.FrameHandler())
	// The assist lab: draft a registration from uploaded files, nothing stored, nothing written to
	// the database (a manual-testing surface for the local model).
	assistLab := NewAssistLab(deps.AssistDrafter, deps.AssistModel, deps.AssistOCR)
	labs.GET("assist", assistLab.InfoHandler())
	labs.POST("assist/extract", assistLab.ExtractHandler())
	labs.POST("assist/draft", assistLab.DraftHandler())
	protected.GET("cases", ListCasesHandler(deps.DB))
	// A case is opened by registering a request, or by registering a scene examined on call: nothing
	// else (docs/scene-collection-plan.md).
	protected.POST("collections", RequireSceneCollection(deps.DB), RegisterCollectionHandler(deps.DB))
	// Notes written at a scene, synced from the device, each to become a collection
	// (docs/scene-examination-plan.md).
	sceneNotes := protected.Group("scene-notes")
	sceneNotes.Use(RequireSceneCollection(deps.DB))
	sceneNotes.POST("", SyncSceneNoteHandler(deps.DB, deps.Storage, deps.Geocoder))
	sceneNotes.GET("", ListSceneNotesHandler(deps.DB, deps.Storage))
	sceneNotes.GET("team", SceneTeamHandler(deps.DB))
	sceneNotes.GET("audios/:audioId", SceneNoteAudioHandler(deps.DB, deps.Storage))
	sceneNotes.GET(":noteId", GetSceneNoteHandler(deps.DB, deps.Storage))
	sceneNotes.DELETE(":noteId", DiscardSceneNoteHandler(deps.DB, deps.Storage))
	sceneNotes.POST(":noteId/audios", AddSceneNoteAudioHandler(deps.DB, deps.Storage))
	protected.GET("cases/years", ListCaseYearsHandler(deps.DB))
	protected.GET("cases/states", ListCaseStatesHandler(deps.DB))

	// Everything about one case: analysts and coordinators read every case, anyone else only the cases
	// where they hold an analysis (distribution.Rights).
	oneCase := protected.Group("cases/:caseId")
	oneCase.Use(CaseAccess(deps.DB))
	oneCase.GET("", GetCaseHandler(deps.DB))
	oneCase.GET("codifications", ListCaseCodificationsHandler(deps.DB))
	oneCase.GET("clusters", ListCaseClustersHandler(deps.DB))
	oneCase.GET("identity-decisions", ListCaseIdentityDecisionsHandler(deps.DB))
	oneCase.GET("analyses", ListCaseAnalysesHandler(deps.DB))
	oneCase.GET("requests", ListCaseRequestsHandler(deps.DB))
	oneCase.GET("material", ListCaseMaterialHandler(deps.DB))
	oneCase.GET("collections", ListCaseOriginsHandler(deps.DB))
	oneCase.GET("request-documents/:fileId", RequestDocumentHandler(deps.DB, deps.Storage))
	oneCase.GET("collection-notes/:fileId", CollectionNoteFileHandler(deps.DB, deps.Storage))
	oneCase.POST("collections/:collectionId/material", ReceiveCollectionMaterialHandler(deps.DB, deps.Storage, deps.Queue))
	oneCase.POST("vestiges", AddVestigeHandler(deps.DB))
	oneCase.POST("vestiges/:vestigeId/seals", ResealHandler(deps.DB))
	oneCase.POST("vestiges/:vestigeId/seals/break", BreakSealHandler(deps.DB))
	oneCase.POST("analyses", OpenFollowUpHandler(deps.DB))
	oneCase.GET("videos", ListVideosHandler(deps.DB))
	oneCase.POST("videos", AddVideoHandler(deps.DB, deps.Storage, deps.Queue))
	oneCase.POST("videos/:fileId/frames", ExtractFrameHandler(deps.DB, deps.Storage, deps.Queue))
	oneCase.GET("videos/:fileId/content", VideoContentHandler(deps.DB, deps.Storage))
	oneCase.POST("videos/:fileId/frame-faces", FrameFacesHandler(deps.DB, deps.Storage, deps.FaceVision))
	oneCase.POST("videos/:fileId/reprocess", ReprocessVideoHandler(deps.DB, deps.Queue))
	oneCase.PUT("traces/:traceId/role", SetTraceRoleHandler(deps.DB))
	oneCase.GET("analyses/:analysisId/assignments", AnalysisAssignmentsHandler(deps.DB))
	oneCase.GET("analyses/:analysisId/report", GetReportHandler(deps.DB))
	oneCase.GET("analyses/:analysisId/report/draft", ReportDraftHandler(deps.DB, deps.Storage))
	oneCase.PUT("analyses/:analysisId/report/draft", SaveReportDraftHandler(deps.DB, deps.Storage))
	oneCase.POST("analyses/:analysisId/report/draft/refresh", RefreshReportDraftHandler(deps.DB, deps.Storage))
	oneCase.POST("analyses/:analysisId/report", IssueReportHandler(deps.DB, deps.Storage, deps.ReportRenderer))
	oneCase.GET("analyses/:analysisId/report/document", ReportDocumentHandler(deps.DB, deps.Storage))
	oneCase.POST("analyses/:analysisId/report/deliveries", DeliverReportHandler(deps.DB))
	oneCase.GET("analyses/:analysisId/pairs", AnalysisWorksheetHandler(deps.DB))
	oneCase.POST("analyses/:analysisId/examiner-pairs", AddExaminerPairsHandler(deps.DB))
	oneCase.DELETE("analyses/:analysisId/examiner-pairs", RemoveExaminerPairHandler(deps.DB))
	// The first examiner of a facial review searches the register from one of the case's faces, at a threshold of
	// their own, for candidates to add beside the matcher's: logged as a face search on the case, as intelligence's.
	oneCase.POST("analyses/:analysisId/traces/:traceId/face-search", ExaminerFaceSearchHandler(deps.DB), LogAccess(deps.DB, accessFaceSearch, "caseId"), SearchByTraceHandler(deps.DB))
	oneCase.PUT("analyses/:analysisId/suitability", AssessTraceHandler(deps.DB))
	oneCase.GET("analyses/:analysisId/pairs/image", PairImageHandler(deps.DB, deps.Storage))
	oneCase.PUT("analyses/:analysisId/decisions", SaveDraftHandler(deps.DB))
	oneCase.POST("analyses/:analysisId/submit", SubmitStepHandler(deps.DB, deps.Queue))
	oneCase.POST("evidences", AddEvidenceHandler(deps.DB, deps.Storage))
	oneCase.DELETE("evidences/:evidenceId", DeleteEvidenceHandler(deps.DB))
	oneCase.GET("evidences/:evidenceId/download", DownloadEvidenceHandler(deps.DB, deps.Storage))
	oneCase.POST("codifications/compare", CompareFacesHandler(deps.DB, deps.Storage, deps.FaceVision))
	oneCase.POST("evidences/:evidenceId/detect-faces", DetectFacesHandler(deps.DB, deps.Storage, deps.FaceVision))
	oneCase.GET("evidences/:evidenceId/traces", ListTracesHandler(deps.DB))
	oneCase.POST("evidences/:evidenceId/traces", CreateTracesHandler(deps.DB, deps.Queue))
	oneCase.DELETE("evidences/:evidenceId/traces/:traceId", DeleteTraceHandler(deps.DB))
	oneCase.GET("evidences/:evidenceId/traces/:traceId/points", ListPointsHandler(deps.DB))
	oneCase.POST("evidences/:evidenceId/traces/:traceId/points", AddPointsHandler(deps.DB))
	oneCase.PUT("evidences/:evidenceId/traces/:traceId/points/:pointId", UpdatePointHandler(deps.DB))
	oneCase.DELETE("evidences/:evidenceId/traces/:traceId/points/:pointId", DeletePointHandler(deps.DB))
	oneCase.POST("evidences/:evidenceId/traces/:traceId/codification-image", SaveCodificationImageHandler(deps.DB, deps.Storage, deps.Queue))
	oneCase.GET("evidences/:evidenceId/traces/:traceId/codifications", ListCodificationVersionsHandler(deps.DB))
	oneCase.POST("evidences/:evidenceId/traces/:traceId/codifications/preview", PreviewCodificationVersionHandler(deps.DB, deps.Storage))
	oneCase.POST("evidences/:evidenceId/traces/:traceId/codifications", CreateCodificationVersionHandler(deps.DB, deps.Storage, deps.Queue))
	oneCase.PUT("evidences/:evidenceId/traces/:traceId/codifications/:codificationId/recognition", SetRecognitionVersionHandler(deps.DB, deps.Queue))
	oneCase.DELETE("evidences/:evidenceId/traces/:traceId/codifications/:codificationId", DeleteCodificationVersionHandler(deps.DB))
	oneCase.GET("evidences/:evidenceId/traces/:traceId/codifications/:codificationId/image", CodificationVersionImageHandler(deps.DB, deps.Storage))

	// A person's identity is for examiners and analysts; the rest of the person page, and every
	// intelligence view, for analysts only.
	identity := protected.Group("persons")
	identity.Use(RequirePersonIdentity(deps.DB))
	identity.GET("search", SearchPersonsHandler(deps.DB))
	identity.GET("by-number/:number", GetPersonIDByNumberHandler(deps.DB))
	identity.GET(":personId/identity", GetPersonIdentityHandler(deps.DB))
	identity.GET(":personId/identity-files/:identityFileId/download", DownloadIdentityFileHandler(deps.DB, deps.Storage))

	intelligence := protected.Group("")
	intelligence.Use(RequireIntelligence(deps.DB))
	// Each read of a person's history is logged (access_log), as are case reads by someone who
	// holds none of the case's analyses (CaseAccess).
	intelligence.POST("persons/search-by-face", LogAccess(deps.DB, accessFaceSearch, ""), SearchPersonsByFaceHandler(deps.DB, deps.FaceVision))
	// A face search from a case's face, at a threshold the reader picks: logged as a face search on that case.
	intelligence.POST("cases/:caseId/traces/:traceId/face-search", LogAccess(deps.DB, accessFaceSearch, "caseId"), SearchByTraceHandler(deps.DB))
	intelligence.GET("persons/:personId", LogAccess(deps.DB, accessPerson, "personId"), GetPersonProfileHandler(deps.DB))
	intelligence.GET("persons/:personId/clusters", LogAccess(deps.DB, accessPerson, "personId"), ListPersonClustersHandler(deps.DB))
	intelligence.GET("persons/:personId/cases", LogAccess(deps.DB, accessPerson, "personId"), ListPersonCasesHandler(deps.DB))
	intelligence.GET("persons/:personId/occurrences", LogAccess(deps.DB, accessPerson, "personId"), PersonOccurrencesHandler(deps.DB))
	intelligence.GET("persons/:personId/presence-areas", LogAccess(deps.DB, accessPerson, "personId"), PersonPresenceAreasHandler(deps.DB))
	intelligence.GET("persons/:personId/case-links", LogAccess(deps.DB, accessPerson, "personId"), ListPersonCaseLinksHandler(deps.DB))

	// Person articles (docs/person-article-plan.md): reading one is reading the person; a save
	// is recorded by its revision.
	intelligence.GET("persons/:personId/article", LogAccess(deps.DB, accessPerson, "personId"), GetPersonArticleHandler(deps.DB))
	intelligence.PUT("persons/:personId/article", SavePersonArticleHandler(deps.DB))
	// Generating a draft reads the person's whole history (logged as a read); the draft itself
	// is logged in article_templates.
	intelligence.POST("persons/:personId/article/template", LogAccess(deps.DB, accessPerson, "personId"), GeneratePersonArticleTemplateHandler(deps.DB))
	intelligence.GET("persons/:personId/identity-conflicts", LogAccess(deps.DB, accessPerson, "personId"), PersonIdentityConflictsHandler(deps.DB))
	intelligence.GET("persons/:personId/link-counts", LogAccess(deps.DB, accessPerson, "personId"), GetPersonLinkCountsHandler(deps.DB))
	intelligence.GET("persons/:personId/article/history", LogAccess(deps.DB, accessPerson, "personId"), GetPersonArticleHistoryHandler(deps.DB))
	intelligence.GET("persons/:personId/article/revisions/:number", LogAccess(deps.DB, accessPerson, "personId"), GetPersonArticleRevisionHandler(deps.DB))
	intelligence.GET("persons/:personId/article/backlinks", LogAccess(deps.DB, accessPerson, "personId"), GetPersonBacklinksHandler(deps.DB))
	intelligence.GET("cases/:caseId/article-backlinks", LogAccess(deps.DB, accessCase, "caseId"), GetCaseBacklinksHandler(deps.DB))
	intelligence.GET("mentions/search", SearchMentionsHandler(deps.DB))

	// The AI mode (docs/ask-plan.md): each question is recorded in ask_queries.
	intelligence.GET("ask", AskInfoHandler(deps.DB, deps.AskModel))
	intelligence.POST("ask", AskHandler(deps.DB, deps.AskModel))

	// Intelligence operations (docs/operations-plan.md).
	intelligence.GET("operations", ListOperationsHandler(deps.DB))
	intelligence.POST("operations", CreateOperationHandler(deps.DB))
	intelligence.GET("operations/:slug", GetOperationHandler(deps.DB))
	intelligence.PUT("operations/:slug", UpdateOperationHandler(deps.DB))

	// Following persons and clusters (docs/follow-plan.md): :kind is person or cluster.
	intelligence.GET("follows", ListFollowsHandler(deps.DB))
	intelligence.GET("follows/:kind/:id", GetFollowHandler(deps.DB))
	intelligence.PUT("follows/:kind/:id", FollowHandler(deps.DB))
	intelligence.DELETE("follows/:kind/:id", UnfollowHandler(deps.DB))

	intelligence.GET("clusters", ListClustersHandler(deps.DB))
	intelligence.GET("clusters/graph", ClustersGraphHandler(deps.DB))
	intelligence.GET("clusters/:clusterId", GetClusterHandler(deps.DB))
	intelligence.GET("clusters/:clusterId/occurrences", ClusterOccurrencesHandler(deps.DB))
	intelligence.GET("clusters/:clusterId/presence-areas", ClusterPresenceAreasHandler(deps.DB))

	// What the occurrence form needs: a coordinator registering a request creates the occurrence
	// it cites (docs/facial-reports-plan.md, "Request first"); the map and the rest stay
	// intelligence's.
	occurrenceForm := protected.Group("")
	occurrenceForm.Use(RequireOccurrenceForm(deps.DB))
	intelligence.GET("occurrences/map", OccurrenceMapHandler(deps.DB))
	occurrenceForm.GET("occurrences/types", OccurrenceTypesHandler(deps.DB))
	intelligence.GET("occurrences/years", OccurrenceYearsHandler(deps.DB))
	occurrenceForm.GET("occurrences/search", SearchOccurrencesHandler(deps.DB))
	intelligence.POST("occurrences", CreateOccurrenceHandler(deps.DB))
	oneCase.GET("occurrence", CaseOccurrenceHandler(deps.DB))
	oneCase.PUT("occurrence", RequireIntelligence(deps.DB), LinkCaseOccurrenceHandler(deps.DB))
	occurrenceForm.GET("locations/nearby", NearbyLocationsHandler(deps.DB))
	occurrenceForm.GET("geocode/search", GeocodeSearchHandler(deps.Geocoder))
	occurrenceForm.GET("geocode/reverse", GeocodeReverseHandler(deps.Geocoder))

	if deps.Register != nil {
		deps.Register(router, protected)
	}
	return router
}
