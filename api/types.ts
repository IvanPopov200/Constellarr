// Generated from the backend's Go structs by `make types`; edit the structs, not this file.

// From ai/ai.go
// Config holds the provider settings; APIKey is write-only in API responses.
export type AiConfig = {
    baseURL: string;
    apiKey?: string;
    model: string;
    maxTokens: number;
    temperature: number;
    apiKeyConfigured: boolean;
};

// From ai/ai.go
export type AiTestResult = {
    ok: boolean;
    error?: string;
    models?: string[];
};

// From api/folders.go
export type ApiFolderListing = {
    path: string;
    parent: string;
    folders: string[] | null;
    truncated: boolean;
};

// From api/health.go
export type ApiHealthResponse = {
    status: string;
    database: string;
};

// From api/settings.go
export type ApiIndexerView = {
    id: string;
    name: string;
    url: string;
    apiKeyConfigured: boolean;
    enabled: boolean;
    categories: number[] | null;
    status: DownloadsIndexerStatus;
};

// From api/onboarding.go
export type ApiOnboarding = {
    step: string;
    methods: string[] | null;
};

// From api/settings.go
export type ApiServerView = {
    id: string;
    name: string;
    host: string;
    port: number;
    tls: boolean;
    username: string;
    passwordConfigured: boolean;
    connections: number;
    backup: boolean;
    enabled: boolean;
};

// From api/settings.go
export type ApiSettingsResponse = {
    indexers: ApiIndexerView[] | null;
    servers: ApiServerView[] | null;
    storage: ApiSettingsResponseStorage;
    revision: string;
};

// From api/settings.go
export type ApiSettingsResponseStorage = {
    directory: string;
};

// From api/settings.go
export type ApiSource = {
    name: string;
    configured: boolean;
    host?: string;
    port?: number;
    connections?: number;
};

// From api/settings.go
export type ApiTestResult = {
    ok: boolean;
    error?: string;
};

// From applog/applog.go
export type ApplogEntry = {
    time: string;
    level: string;
    component?: string;
    message: string;
    attrs?: Record<string, string>;
};

// From auth/store.go
export type AuthAuditEntry = {
    at: string;
    actorId: string;
    actorName: string;
    action: string;
    target: string;
    outcome: string;
};

// From auth/devices.go
export type AuthDeviceAccess = {
    user: AuthUser;
    token: string;
    id: string;
};

// From auth/jellyfin.go
export type AuthJellyfinConflict = {
    userId: string;
    name: string;
    jellyfinId: string;
    jellyfinName: string;
};

// From auth/routes.go
// jellyfinSetup connects an existing Jellyfin server and claims setup with a Jellyfin administrator.
export type AuthJellyfinSetup = {
    url: string;
    apiKey: string;
    publicURL?: string;
    name: string;
    password: string;
};

// From auth/jellyfin.go
export type AuthJellyfinStatus = {
    connected: boolean;
    defaultRole: string;
    syncedAt: string | null;
    error: string;
    notes: string[] | null;
    conflicts: AuthJellyfinConflict[] | null;
};

// From auth/playback.go
export type AuthPlaybackSession = {
    serverURL: string;
    userId: string;
    accessToken: string;
};

// From auth/store.go
export type AuthRole = {
    id: string;
    name: string;
    builtin: boolean;
    permissions: string[] | null;
};

// From auth/routes.go
// signIn is the account name and password that setup, login and Jellyfin login read.
export type AuthSignIn = {
    name: string;
    password: string;
};

// From auth/store.go
// Token hides the secret, which is only returned at creation.
export type AuthToken = {
    id: string;
    name: string;
    permissions: string[] | null;
    createdAt: string;
    expiresAt: string | null;
    lastUsedAt: string | null;
    device: boolean;
};

// From auth/store.go
// User permissions are the union of the grants of its roles.
export type AuthUser = {
    id: string;
    name: string;
    active: boolean;
    roles: string[] | null;
    permissions: string[] | null;
    createdAt: string;
    lastLoginAt: string | null;
    jellyfinId: string;
    jellyfinRemoved: boolean;
    hasPassword: boolean;
};

// From cloud/types.go
export type CloudDiagnosis = {
    code: string;
    advice: string;
};

// From cloud/types.go
export type CloudFailure = {
    code: string;
    count: number;
};

// From cloud/types.go
export type CloudPersonalization = {
    available: boolean;
    enabled: boolean;
};

// From cloud/types.go
export type CloudPlatform = {
    os: string;
    arch: string;
    completed: number;
    failed: number;
};

// From cloud/types.go
export type CloudPreference = {
    enabled: boolean;
};

// From cloud/types.go
export type CloudReport = {
    version: string;
    errors?: CloudFailure[];
    platform?: CloudPlatform;
};

// From cloud/types.go
export type CloudSettings = {
    enabled: boolean;
    policy: number;
    diagnostics: boolean;
    analytics: boolean;
    ai: boolean;
};

// From cloud/types.go
export type CloudStatus = CloudSettings & {
    available: boolean;
    endpoint: string;
    decided: boolean;
    legacy: boolean;
    aiAvailable: boolean;
    acceptedAt?: string;
    pendingSync: boolean;
    previousEndpoints?: string[];
    pendingRemoval: boolean;
    lastReportAt?: string;
    report?: CloudReport;
    diagnoses?: CloudDiagnosis[];
};

// From discovery/types.go
export type DiscoveryAIStatus = {
    configured: boolean;
};

// From discovery/types.go
export type DiscoveryAcceptInput = {
    candidate?: number | null;
    action?: string;
    message?: string;
    profileId?: string;
    subtitleProfileId?: string;
    rootId?: string;
    monitored?: boolean | null;
    monitorMode?: string;
};

// From discovery/types.go
export type DiscoveryAcceptResult = {
    action: string;
    request?: DiscoveryRequest;
    libraryId?: string;
    recommendation: DiscoveryRecommendation;
};

// From discovery/explore.go
// AddOptions carries only the profile and root folder choices an adder needs, without the settings behind them.
export type DiscoveryAddOptions = {
    profiles: DiscoveryAddProfile[] | null;
    subtitleProfiles: DiscoveryAddProfile[] | null;
    movieRoots: MoviesRootFolder[] | null;
    tvRoots: MoviesRootFolder[] | null;
};

// From discovery/explore.go
export type DiscoveryAddProfile = {
    id: string;
    name: string;
};

// From discovery/types.go
// ApprovalState records the approver's edits so an interrupted approval can resume unchanged.
export type DiscoveryApprovalState = {
    profileId?: string;
    // SubtitleProfileID is a subtitle profile or movies.NoSubtitles; empty keeps the title's selection or the default.
    subtitleProfileId?: string;
    rootId?: string;
    monitored: boolean;
    monitorMode?: string;
    // Manual turns off automatic downloads so a release is chosen by hand; it is kept so a resumed approval stays manual.
    manual?: boolean;
};

// From discovery/types.go
export type DiscoveryApproveInput = {
    profileId?: string;
    subtitleProfileId?: string;
    rootId?: string;
    monitored?: boolean | null;
    monitorMode?: string;
    note?: string;
    // Search is "auto" (the default) to search right away or "manual" to leave the release to the approver.
    search?: string;
};

// From discovery/types.go
export type DiscoveryCalendarEntry = {
    id: string;
    mediaType: "movie" | "music" | "tv";
    source: string;
    title: string;
    subtitle: string;
    date: string;
    year: number;
    poster: string;
    libraryId: string;
    status: string;
    imdbId?: string;
    season?: number;
    episode?: number;
    artist?: string;
    episodeId?: string;
    // AirsAt is an RFC 3339 instant, present only when the air time is known.
    airsAt?: string;
    // Release is cinema, digital, or physical when TMDB lists separate release dates for a movie.
    release?: "cinema" | "digital" | "physical";
    error?: string;
};

// From discovery/types.go
export type DiscoveryCalendarSource = {
    id: string;
    mediaType: "movie" | "music" | "tv";
    available: boolean;
};

// From discovery/types.go
export type DiscoveryCalendarView = {
    entries: DiscoveryCalendarEntry[] | null;
    sources: DiscoveryCalendarSource[] | null;
    from: string;
    to: string;
    // Truncated reports that the range held more than the entry limit, so later entries were left out.
    truncated: boolean;
};

// From discovery/types.go
export type DiscoveryCandidate = {
    title: string;
    artist?: string;
    mediaType: "movie" | "music" | "tv";
    year: number;
    reason: string;
    provider: string;
    providerId: string;
    tmdbId?: number;
    poster: string;
    backdrop?: string;
    rating?: number;
    genres?: string[];
    verified: boolean;
    verification: string;
    accepted: boolean;
    dismissed?: boolean;
};

// From discovery/types.go
export type DiscoveryComment = {
    id: number;
    requestId: string;
    userId: string;
    userName: string;
    body: string;
    createdAt: string;
};

// From discovery/types.go
export type DiscoveryCommentInput = {
    body: string;
};

// From discovery/types.go
export type DiscoveryCreateInput = {
    mediaType: "movie" | "music" | "tv";
    provider?: string;
    providerId: string;
    title: string;
    year?: number;
    poster?: string;
    message?: string;
    // Seasons left out ask for the whole series; a list asks for those seasons only.
    seasons?: number[] | null;
};

// From discovery/types.go
export type DiscoveryDelivery = {
    phase: string;
    available: boolean;
    progress?: number;
    done?: number;
    total?: number;
    jobId?: string;
    message?: string;
    attempts?: number;
    approval?: DiscoveryApprovalState;
};

// From discovery/types.go
export type DiscoveryDetail = {
    request: DiscoveryRequest;
    comments: DiscoveryComment[] | null;
    events: DiscoveryEvent[] | null;
    canApprove: boolean;
    permissions: DiscoveryPermissions;
};

// From discovery/types.go
export type DiscoveryDiscover = {
    results: DiscoveryDiscoverResult[] | null;
    types: ("movie" | "music" | "tv")[] | null;
};

// From discovery/types.go
export type DiscoveryDiscoverResult = {
    mediaType: "movie" | "music" | "tv";
    provider: string;
    providerId: string;
    title: string;
    year: number;
    poster: string;
};

// From discovery/types.go
export type DiscoveryDismissInput = {
    candidate?: number | null;
};

// From discovery/types.go
export type DiscoveryEvent = {
    id: number;
    requestId: string;
    actor: string;
    actorName: string;
    action: string;
    fromStatus: string;
    toStatus: string;
    message: string;
    createdAt: string;
};

// From discovery/explore.go
export type DiscoveryExplore = {
    rows: DiscoveryExploreRow[] | null;
    region: string;
    permissions: DiscoveryPermissions;
};

// From discovery/explore.go
export type DiscoveryExploreCard = {
    mediaType: "movie" | "tv";
    tmdbId: number;
    imdbId?: string;
    title: string;
    year?: number;
    overview: string;
    poster: string;
    backdrop: string;
    rating: number;
    genres?: string[];
    libraryId?: string;
    libraryStatus?: string;
    progress?: number;
    requestId?: string;
    requestStatus?: "approved" | "approving" | "available" | "cancelled" | "pending" | "rejected";
    // RequestNote is the reason a declined request gave, or why adding an approved one last failed.
    requestNote?: string;
    // RequestSeasons are the seasons the caller's request names; none means the whole series.
    requestSeasons?: number[];
};

// From discovery/explore.go
// ExploreInput adds or requests a title; an add follows the library defaults unless it names a profile, folder, or monitoring.
export type DiscoveryExploreInput = {
    mediaType: "movie" | "tv";
    tmdbId: number;
    action?: string;
    profileId?: string;
    subtitleProfileId?: string;
    rootId?: string;
    monitored?: boolean | null;
    monitorMode?: string;
    // Search is auto, the default, to search right after adding, or manual to leave choosing a release to the caller.
    search?: string;
    // Seasons limits a series request to these seasons.
    seasons?: number[] | null;
};

// From discovery/explore.go
export type DiscoveryExploreRow = {
    id: string;
    title: string;
    cards: DiscoveryExploreCard[] | null;
};

// From discovery/title.go
// ExploreSearch is a TMDB title search, marked with library and request state like Explore rows.
export type DiscoveryExploreSearch = {
    cards: DiscoveryExploreCard[] | null;
};

// From discovery/types.go
export type DiscoveryList = {
    requests: DiscoveryRequest[] | null;
    types: ("movie" | "music" | "tv")[] | null;
    canApprove: boolean;
    permissions: DiscoveryPermissions;
};

// From discovery/music.go
export type DiscoveryMusicItem = {
    id: string;
    title: string;
    artist: string;
    album: string;
    year: number;
    poster: string;
    available: boolean;
    status: string;
    error: string;
};

// From discovery/music.go
export type DiscoveryMusicRelease = {
    id: string;
    title: string;
    artist: string;
    album: string;
    type: string;
    releaseDate: string;
    year: number;
    poster: string;
    status: string;
    // Error is already a public reason from the music service and is passed on unchanged.
    error: string;
};

// From discovery/types.go
// Permissions carries the caller's operation rights for one request.
export type DiscoveryPermissions = {
    approve: boolean;
    requestsWrite: boolean;
    libraryWrite: boolean;
};

// From discovery/types.go
export type DiscoveryRecommendation = {
    id: string;
    userId: string;
    model: string;
    mediaType: string;
    input: DiscoveryRecommendationInput;
    candidates: DiscoveryCandidate[] | null;
    warnings: string[] | null;
    acceptedAt: string | null;
    acceptedAction: string;
    acceptedId: string;
    createdAt: string;
};

// From discovery/types.go
export type DiscoveryRecommendationInput = {
    mediaType: string;
    useHistory: boolean;
    titles: string[] | null;
    genres: string[] | null;
    count: number;
};

// From discovery/types.go
export type DiscoveryRecommendationList = {
    recommendations: DiscoveryRecommendation[] | null;
    types: ("movie" | "music" | "tv")[] | null;
    canApprove: boolean;
    permissions: DiscoveryPermissions;
};

// From discovery/types.go
export type DiscoveryRejectInput = {
    reason: string;
};

// From discovery/types.go
export type DiscoveryRequest = {
    id: string;
    userId: string;
    userName: string;
    mediaType: "movie" | "music" | "tv";
    provider: string;
    providerId: string;
    title: string;
    year: number;
    poster: string;
    status: "approved" | "approving" | "available" | "cancelled" | "pending" | "rejected";
    message: string;
    decisionNote: string;
    decidedBy: string;
    decidedByName: string;
    decidedAt: string | null;
    libraryId: string;
    delivery: DiscoveryDelivery;
    createdAt: string;
    updatedAt: string;
    // Seasons names the requested seasons of a series; empty asks for the whole series, including seasons that air later.
    seasons: number[] | null;
    // DeferredSeasons, on an approval response only, are approved seasons the provider could not list yet, searched later.
    deferredSeasons?: number[];
};

// From discovery/types.go
export type DiscoveryTailoredView = {
    recommendation: DiscoveryRecommendation | null;
    aiConfigured: boolean;
    refreshing: boolean;
    signals: string[] | null;
    permissions: DiscoveryPermissions;
};

// From discovery/title.go
export type DiscoveryTitlePerson = {
    id: number;
    name: string;
    role: string;
    photo: string;
};

// From discovery/title.go
export type DiscoveryTitleSeason = {
    number: number;
    name: string;
};

// From discovery/title.go
export type DiscoveryTitleVideo = {
    key: string;
    name: string;
    type: string;
};

// From discovery/title.go
// TitleView is what TMDB adds to a title page: artwork, trailers, and people; related titles load separately.
// Metadata and Card describe the title itself for an Explore title page that has no library entry.
export type DiscoveryTitleView = {
    tmdbId: number;
    metadata: MetadataTitle;
    card: DiscoveryExploreCard;
    tagline: string;
    logo: string;
    backdrop: string;
    studio: string;
    keywords: string[] | null;
    trailers: DiscoveryTitleVideo[] | null;
    people: DiscoveryTitlePerson[] | null;
    seasons: DiscoveryTitleSeason[] | null;
    permissions: DiscoveryPermissions;
};

// From discovery/types.go
export type DiscoveryWatchTonightInput = {
    mood?: string;
    mediaType?: string;
    maxMins?: number;
    prompt?: string;
};

// From discovery/types.go
export type DiscoveryWatchTonightPick = {
    libraryId: string;
    mediaType: "movie" | "tv";
    title: string;
    year?: number;
    runtime?: number;
    rating?: number;
    genres?: string[];
    poster: string;
    reason: string;
};

// From discovery/types.go
export type DiscoveryWatchTonightResult = {
    picks: DiscoveryWatchTonightPick[] | null;
    model: string;
    unwatchedOnly: boolean;
    poolSize: number;
};

// From downloads/manager.go
export type DownloadsEpisode = {
    season: number;
    episode: number;
};

// From downloads/config.go
// Indexer is one Newznab indexer; list order is search priority and APIKey is write-only in the API.
export type DownloadsIndexer = {
    id: string;
    name: string;
    url: string;
    apiKey: string;
    enabled: boolean;
    categories: number[] | null;
};

// From downloads/indexers.go
// IndexerFailure says why one indexer gave a search no results or only part of them; Until is set while it is skipped.
export type DownloadsIndexerFailure = {
    indexer: string;
    error: string;
    until?: string;
};

// From downloads/indexers.go
// IndexerStatus is healthy, rate-limited until a time, or failing with the last error and the next retry.
export type DownloadsIndexerStatus = {
    state: string;
    until?: string;
    error?: string;
};

// From downloads/manager.go
export type DownloadsJob = {
    id: string;
    protocol: string;
    releaseId: string;
    title: string;
    status: "cancelled" | "completed" | "downloading" | "failed" | "paused" | "queued" | "extracting" | "repairing" | "verifying";
    pauseReason?: string;
    bytesDone: number;
    bytesTotal: number;
    segmentsDone: number;
    segmentsTotal: number;
    missingSegments: number;
    // BytesPerSecond is the recent network speed while downloading, and zero otherwise.
    bytesPerSecond: number;
    // Step is the work going on beyond fetching articles, and StepPercent how much of it is done once that is known.
    step?: string;
    stepPercent?: number;
    createdAt: string;
    updatedAt: string;
    finishedAt?: string;
    error?: string;
    files: DownloadsOutputFile[] | null;
    link?: DownloadsLink;
    // Replaced marks a failure whose library item was grabbed again later, so it no longer needs attention.
    replaced?: boolean;
    // QueuePosition is the place a user gave the job; jobs without one follow in the order they were added.
    queuePosition?: number;
};

// From downloads/manager.go
// Link is the library item a job was grabbed for; Poster is a local artwork URL when one exists.
export type DownloadsLink = {
    mediaType: "movie" | "music" | "tv";
    libraryId: string;
    title: string;
    artist?: string;
    year?: number;
    poster?: string;
    episodes?: DownloadsEpisode[];
    // Import is pending until the library has taken the finished files, then imported or failed.
    import: string;
};

// From downloads/manager.go
export type DownloadsOutputFile = {
    name: string;
    size: number;
    url: string;
};

// From downloads/storage.go
export type DownloadsStorage = DownloadsStorageSettings & {
    directory: string;
    freeBytes: number;
    totalBytes: number;
    // UsedBytes covers Usenet workspaces and torrent data as of the last sweep.
    usedBytes: number;
    // Hold says how much space is free and needed while downloads wait for it.
    hold?: string;
};

// From downloads/storage.go
// StorageSettings controls how long finished workspaces stay and how much space downloads leave free.
export type DownloadsStorageSettings = {
    retentionHours: number;
    reserveBytes: number;
};

// From events/events.go
// TorrentFigures are a torrent's swarm and upload figures; Usenet transfers leave them out.
export type EventsTorrentFigures = {
    uploadBytesPerSecond: number;
    uploaded: number;
    peers: number;
    seeds: number;
    seedingSeconds: number;
};

// From events/events.go
// Transfer is the live state of one Usenet download or torrent; Topic names its queue.
export type EventsTransfer = Partial<EventsTorrentFigures> & {
    topic: string;
    id: string;
    state: string;
    percent: number;
    bytesPerSecond: number;
    remainingSeconds: number;
    // Step names the work on a download beyond fetching it, and StepPercent how much of it is done once that is known.
    step?: string;
    stepPercent?: number;
};

// From events/events.go
// Update is the live state of an in-app native update.
export type EventsUpdate = {
    stage: string;
    targetVersion?: string;
    fromVersion?: string;
    backupId?: string;
    message?: string;
};

// From indexer/nzbgeek.go
export type IndexerRelease = {
    id: string;
    protocol?: string;
    source?: string;
    seeders?: number;
    title: string;
    size: number;
    published: string;
    imdbId?: string;
    season?: number;
    episode?: number;
    tvdbId?: string;
    artist?: string;
    album?: string;
    year?: number;
};

// From library/library.go
export type LibraryCandidate = {
    // Path is relative to the scan root.
    path: string;
    size: number;
    title: string;
    year: number;
    imdbId: string;
    quality: string;
};

// From metadata/types.go
export type MetadataRating = {
    source: string;
    value: string;
};

// From metadata/tmdb.go
// ReleaseDates holds a movie's earliest theatrical, digital, and physical release dates as YYYY-MM-DD.
export type MetadataReleaseDates = {
    cinema?: string;
    digital?: string;
    physical?: string;
};

// From metadata/types.go
export type MetadataTitle = {
    imdbId: string;
    title: string;
    year: number;
    type: string;
    totalSeasons?: number;
    released: string;
    rating: number | null;
    votes: number;
    runtime: number;
    directors: string[] | null;
    cast: string[] | null;
    genres: string[] | null;
    languages: string[] | null;
    countries: string[] | null;
    certification: string;
    poster: string;
    plot: string;
    // Ratings lists OMDb's critic scores, such as Rotten Tomatoes and Metacritic, as the source prints them.
    ratings?: MetadataRating[];
};

// From migration/cutover.go
// ActiveView is cheap enough for every page load: the hold count and the import to resume, if any.
export type MigrationActiveView = {
    held: number;
    importing: boolean;
    plan?: MigrationPlanView;
    input?: MigrationApplyInput;
};

// From migration/secrets.go
export type MigrationApp = "bazarr" | "jellyfin" | "lidarr" | "nzbget" | "prowlarr" | "radarr" | "sabnzbd" | "sonarr" | "transmission";

// From migration/apply.go
// ApplyInput carries the explicit mappings and source selections the wizard collected.
export type MigrationApplyInput = {
    movies: boolean;
    tv: boolean;
    music: boolean;
    files: boolean;
    naming: boolean;
    providers: boolean;
    subtitles: boolean;
    torrents: boolean;
    torrentJobs: boolean;
    createProfiles: boolean;
    retryFailed: boolean;
    moviesRoots: Record<string, string> | null;
    tvRoots: Record<string, string> | null;
    musicRoots: Record<string, string> | null;
    torrentRoots: Record<string, string> | null;
    profiles: Record<string, string> | null;
    musicProfiles: Record<string, string> | null;
    indexer: string; // Indexer, Usenet, and UsenetFallbacks come from older wizards; every indexer and server is imported.
    usenet: string;
    usenetFallbacks: string[] | null;
    torznab: string[] | null;
    redownload: string[] | null;
    connections: MigrationConnection[] | null;
    indexerKeys?: Record<string, string>;
    usenetCredentials?: Record<string, MigrationUsenetCredential>;
};

// From migration/apply.go
export type MigrationApplyResult = {
    planId: string;
    status: "applied" | "applying" | "finished" | "partial" | "ready";
    remaining: number;
    totals: MigrationItemTotals;
    applied: MigrationPlanItem[] | null;
    failures: MigrationPlanItem[] | null;
    message?: string;
};

// From migration/cutover.go
export type MigrationAreaStatus = {
    area: "movies" | "music" | "tv";
    held: number;
    withFiles: number;
    missing: number;
    unregistered: number;
    duplicates: number;
    duplicatesChecked: boolean;
};

// From migration/secrets.go
// Connection describes one source application; credentials stay in memory for the live plan.
export type MigrationConnection = {
    app: MigrationApp;
    url: string;
    apiKey?: string;
    username?: string;
    password?: string;
};

// From migration/routes.go
export type MigrationConnectionTest = {
    app: MigrationApp;
    ok: boolean;
    version?: string;
    error?: string;
    code?: string;
};

// From migration/plan.go
export type MigrationCounts = {
    movies: number;
    series: number;
    files: number;
    artists: number;
    albums: number;
    profiles: number;
    roots: number;
    indexers: number;
    newsServers: number;
    torrents: number;
    languages: number;
};

// From migration/cutover.go
export type MigrationFinishResult = {
    released: number;
    unmonitored: string[] | null;
    jellyfinRefreshed: boolean;
    jellyfinError?: string;
    jellyfinErrorCode?: string;
};

// From migration/plan.go
// IndexerPlan is one NZB indexer; every one is imported in priority order.
export type MigrationIndexerPlan = {
    key: string;
    source: MigrationApp;
    name: string;
    url: string;
    apiKeySet: boolean;
    apiKeyMasked?: boolean;
    notes?: string[];
};

// From migration/plan.go
export type MigrationItemTotals = {
    total: number;
    pending: number;
    done: number;
    failed: number;
    skipped: number;
};

// From migration/plan.go
export type MigrationJellyfinPlan = {
    version: string;
    product: string;
    libraries: Record<string, number> | null;
    locations: number;
};

// From migration/plan.go
export type MigrationMedia = "movies" | "music" | "tv";

// From migration/plan.go
// MusicPlanView is the client-facing music plan without the full artist list.
export type MigrationMusicPlanView = {
    roots: MigrationRootPlan[] | null;
    profiles: MigrationMusicProfilePlan[] | null;
    naming: MigrationNamingPlan[] | null;
    counts: MigrationCounts;
};

// From migration/plan.go
export type MigrationMusicProfilePlan = {
    source: MigrationApp;
    key: string;
    name: string;
    formats: string[] | null;
    losslessOnly: boolean;
    minBitrateKbps: number;
    cutoff: string;
    upgrade: boolean;
    suggestedProfileId?: string;
    unsupported?: string[];
};

// From migration/plan.go
export type MigrationNamingPlan = {
    source: MigrationApp;
    media: MigrationMedia;
    folder: string;
    file: string;
    applicable: boolean;
    unsupported?: string[];
};

// From migration/cutover.go
// PathCheck reports what Constellarr can do with one mapped folder before anything is applied.
export type MigrationPathCheck = {
    path: string;
    visible: boolean;
    readable: boolean;
    writable: boolean;
    // Hardlinks is true when the folder shares a mount with the download folder, and absent when that cannot be told.
    hardlinks?: boolean;
    problem?: string;
};

// From migration/plan.go
export type MigrationPlanItem = {
    position: number;
    kind: string;
    target: string;
    label: string;
    status: "pending" | "done" | "failed" | "skipped";
    message: string;
};

// From migration/plan.go
// PlanView is the client-facing plan with progress instead of the full catalog lists.
export type MigrationPlanView = {
    id: string;
    status: "applied" | "applying" | "finished" | "partial" | "ready";
    createdAt: string;
    expiresAt: string;
    sources: MigrationSourcePlan[] | null;
    counts: MigrationCounts;
    roots: MigrationRootPlan[] | null;
    profiles: MigrationProfilePlan[] | null;
    naming: MigrationNamingPlan[] | null;
    indexers: MigrationIndexerPlan[] | null;
    usenetSources: MigrationUsenetPlan[] | null;
    torznab: MigrationTorznabPlan[] | null;
    music?: MigrationMusicPlanView;
    jellyfin?: MigrationJellyfinPlan;
    subtitles?: MigrationSubtitlePlan;
    torrents?: MigrationTorrentPlan;
    warnings: string[] | null;
    unsupported: MigrationUnsupported[] | null;
    totals: MigrationItemTotals;
    failures: MigrationPlanItem[] | null;
    skipped: MigrationPlanItem[] | null;
};

// From migration/plan.go
export type MigrationProfilePlan = {
    source: MigrationApp;
    key: string;
    name: string;
    qualities: string[] | null;
    cutoff: string;
    upgrade: boolean;
    minMb: number;
    maxMb: number;
    language: string;
    suggestedProfileId?: string;
    unsupported?: string[];
};

// From migration/plan.go
export type MigrationRootPlan = {
    source: MigrationApp;
    media: MigrationMedia;
    path: string;
    accessible: boolean;
    suggestedLocalPath?: string;
    check?: MigrationPathCheck;
};

// From migration/plan.go
export type MigrationSourcePlan = {
    app: MigrationApp;
    version: string;
    error?: string;
    code?: string;
};

// From migration/cutover.go
// StatusView is the verify step: what the migration holds and whether the library folders stayed clean.
export type MigrationStatusView = {
    held: number;
    // Importing is true while a started import still has items left; Finish waits for it.
    importing: boolean;
    areas: MigrationAreaStatus[] | null;
    duplicates: string[] | null;
    // Unregistered names what the old apps had on disk that Constellarr did not register; Finish leaves it unmonitored.
    unregistered: string[] | null;
};

// From migration/plan.go
export type MigrationSubtitleLanguagePlan = {
    code: string;
    forced: boolean;
    hi: boolean;
};

// From migration/plan.go
export type MigrationSubtitlePlan = {
    source: MigrationApp;
    version: string;
    languages: string[] | null;
    languageEquals?: string[];
    singleLanguage: boolean;
    minimumScore: number;
    minimumScoreMovie: number;
    upgradeSubtitles: boolean;
    adaptiveSearching: boolean;
    searchHours: number;
    defaultProfile?: string;
    movieProfile?: string;
    profiles: MigrationSubtitleProfilePlan[] | null;
    providerPlans: MigrationSubtitleProviderPlan[] | null;
    providers: string[] | null;
    sync: MigrationSubtitleSyncPlan;
};

// From migration/plan.go
export type MigrationSubtitleProfilePlan = {
    key: string;
    name: string;
    languages: MigrationSubtitleLanguagePlan[] | null;
    cutoff: number;
    // SkipAudioLanguages comes from Bazarr's per-language audio exclusion, which Constellarr applies to the whole profile.
    skipAudioLanguages?: boolean;
    unsupported?: string[];
};

// From migration/plan.go
// SubtitleProviderPlan describes one Bazarr provider account mapped onto a Constellarr provider.
export type MigrationSubtitleProviderPlan = {
    key: string;
    name: string;
    type: string;
    endpoint?: string;
    usernameSet: boolean;
    usernameMasked?: boolean;
    passwordSet: boolean;
    passwordMasked?: boolean;
    unsupported?: string[];
};

// From migration/plan.go
export type MigrationSubtitleSyncPlan = {
    enabled: boolean;
    maxOffsetSeconds: number;
    threshold: number;
    movieThreshold: number;
    noFixFramerate: boolean;
    goldenSection: boolean;
};

// From migration/plan.go
export type MigrationTorrentFilePlan = {
    name: string;
    size: number;
    done: number;
};

// From migration/plan.go
export type MigrationTorrentPlan = {
    source: MigrationApp;
    version: string;
    downloadDir: string;
    incompleteDir?: string;
    speedLimitDown: number;
    speedLimitUp: number;
    speedDownEnabled: boolean;
    speedUpEnabled: boolean;
    seedRatioLimit: number;
    seedRatioLimited: boolean;
    idleSeedingMinutes: number;
    idleSeedingLimited: boolean;
    dhtEnabled: boolean;
    pexEnabled: boolean;
    downloadQueueSize: number;
    torrents: number;
    labels?: string[];
    transfers?: MigrationTorrentTransfer[];
};

// From migration/plan.go
export type MigrationTorrentTransfer = {
    name: string;
    hash: string;
    magnetLink?: string;
    status: number;
    percentDone: number;
    downloadDir: string;
    labels?: string[];
    bytesDone: number;
    totalSize: number;
    trackerHosts?: string[];
    files?: MigrationTorrentFilePlan[];
    uploadRatio: number;
    addedAt: string;
    finished: boolean;
    private?: boolean;
    // The torrent's own Transmission seed limits, with unlimited as the largest value; nil follows the session settings.
    seedRatioLimit?: number;
    seedIdleMinutes?: number;
};

// From migration/plan.go
// TorznabPlan is one Prowlarr torrent indexer that the torrent module can search directly.
export type MigrationTorznabPlan = {
    key: string;
    source: MigrationApp;
    name: string;
    url: string;
    protocol: string;
    apiKeySet: boolean;
};

// From migration/plan.go
export type MigrationUnsupported = {
    area: string;
    detail: string;
};

// From migration/apply.go
// UsenetCredential supplies credentials hidden by a source client during Apply; never stored in the plan.
export type MigrationUsenetCredential = {
    username?: string;
    password?: string;
};

// From migration/plan.go
// UsenetPlan is one news server; every one is imported in priority order, keeping its primary or backup role.
export type MigrationUsenetPlan = {
    key: string;
    source: MigrationApp;
    name: string;
    backup: boolean;
    host: string;
    port: number;
    usernameSet: boolean;
    usernameMasked?: boolean;
    passwordMasked?: boolean;
    connections: number;
    tls: boolean;
    notes?: string[];
};

// From movies/types.go
export type MoviesAddInput = {
    imdbId?: string;
    metadata?: MetadataTitle;
    monitored?: boolean;
    // AutoDownload omitted follows Monitored, which is what monitoring meant before the two were separate.
    autoDownload?: boolean | null;
    profileId?: string;
    subtitleProfileId?: string;
    rootId?: string;
    tags?: string[] | null;
    collection?: string;
};

// From movies/automation.go
// AutoSearchResult is what an automatic search for one title grabbed, or why it grabbed nothing.
export type MoviesAutoSearchResult = {
    grabbed: number;
    jobs: DownloadsJob[] | null;
    considered: number;
    reason?: string;
};

// From movies/types.go
export type MoviesBulkInput = {
    ids: string[] | null;
    monitored?: boolean | null;
    autoDownload?: boolean | null;
    profileId?: string | null;
    subtitleProfileId?: string | null;
    rootId?: string | null;
    tags?: string[] | null;
    collection?: string | null;
};

// From movies/service_types.go
export type MoviesCandidate = LibraryCandidate & {
    matchedMovieId?: string;
    inLibrary?: boolean;
    error?: string;
};

// From movies/types.go
export type MoviesConfig = {
    rootFolders: MoviesRootFolder[] | null;
    folderTemplate: string;
    fileTemplate: string;
    importMode: string;
    writeNFO: boolean;
    pollMinutes: number;
    searchHours: number;
    minimumAvailability: string;
    releaseRegion: string;
    retryFailed: boolean;
    metadataURL: string;
    metadataAPIKey?: string;
    metadataKeyConfigured: boolean;
    metadataConfigured: boolean;
    metadataPausedUntil?: string;
    tmdbAPIKey?: string;
    clearTMDBKey?: boolean;
    tmdbKeyConfigured: boolean;
    tmdbConfigured: boolean;
    jellyfinURL: string;
    jellyfinAPIKey?: string;
    jellyfinConfigured: boolean;
    jellyfinPublicURL: string;
    webhookURL: string;
};

// From movies/types.go
export type MoviesConnectionTests = {
    metadata: MoviesTestResult;
    tmdb: MoviesTestResult;
    jellyfin: MoviesTestResult;
};

// From movies/types.go
export type MoviesFile = {
    rootId: string;
    path: string;
    size: number;
    quality: string;
    score: number;
    importedAt: string;
    missing?: boolean;
};

// From movies/types.go
export type MoviesHistory = {
    id: number;
    movieId: string;
    type: string;
    message: string;
    createdAt: string;
};

// From movies/types.go
export type MoviesImportInput = {
    rootId: string;
    path: string;
    movieId?: string;
    imdbId?: string;
};

// From movies/jellyfin_home.go
// JellyfinItem is one card of a person's Continue watching or Next up row; the API fills the library fields.
export type MoviesJellyfinItem = {
    id: string;
    mediaType: string;
    title: string;
    episodeTitle?: string;
    // Season and Episode are absent when Jellyfin has no numbering; season 0 holds specials.
    season?: number;
    episode?: number;
    year?: number;
    progress?: number;
    minutesLeft?: number;
    // Image and URL use the public Jellyfin address and stay empty without one.
    image: string;
    url: string;
    libraryId?: string;
    episodeId?: string;
};

// From movies/jellyfin_home.go
export type MoviesJellyfinRows = {
    continueWatching: MoviesJellyfinItem[] | null;
    nextUp: MoviesJellyfinItem[] | null;
};

// From movies/types.go
export type MoviesMovie = {
    id: string;
    metadata: MetadataTitle;
    releaseDates?: MetadataReleaseDates;
    monitored: boolean;
    autoDownload: boolean;
    profileId: string;
    // SubtitleProfileID picks the subtitle language profile; empty follows the default and NoSubtitles turns subtitles off.
    subtitleProfileId: string;
    rootId: string;
    tags: string[] | null;
    collection: string;
    files: MoviesFile[] | null;
    status: string;
    addedAt: string;
    updatedAt: string;
    lastSearchAt: string | null;
    error: string;
    // JobID names the download behind a running, paused, or failed state, for queue actions.
    jobId?: string;
    jobProtocol?: string;
    // Progress is the running transfer's completed percentage, absent while queued or processing.
    progress?: number;
    // Step and StepPercent mirror the download's work beyond fetching, such as verifying or importing.
    step?: string;
    stepPercent?: number;
};

// From movies/service_types.go
export type MoviesRelease = IndexerRelease & {
    decision: QualityDecision;
    // Overridable is false when Grab refuses the release even with override.
    overridable: boolean;
};

// From movies/types.go
export type MoviesRenameFile = {
    from: string;
    to: string;
};

// From movies/types.go
export type MoviesRenameResult = {
    files: MoviesRenameFile[] | null;
    applied: boolean;
};

// From movies/types.go
export type MoviesRootFolder = {
    id: string;
    path: string;
};

// From movies/types.go
export type MoviesSyncResult = {
    searched: number;
    queued: number;
    imported: number;
};

// From movies/types.go
export type MoviesTestResult = {
    ok: boolean;
    error?: string;
    code?: string;
};

// From movies/types.go
// UpdateInput takes a whole movie; an omitted autoDownload or subtitleProfileId keeps the saved choice for clients that predate it.
export type MoviesUpdateInput = Omit<MoviesMovie, "autoDownload" | "subtitleProfileId"> & {
    autoDownload?: boolean | null;
    subtitleProfileId?: string | null;
};

// From movies/types.go
export type MoviesWatchlist = {
    id: string;
    name: string;
    url: string;
    imdbIds: string[] | null;
    monitor: boolean;
    autoDownload: boolean;
    profileId: string;
    rootId: string;
    intervalHours: number;
    lastSyncAt: string | null;
    error: string;
};

// From movies/types.go
// WatchlistInput lets a client that predates autoDownload omit it, keeping Monitor's old meaning of downloading.
export type MoviesWatchlistInput = Omit<MoviesWatchlist, "autoDownload"> & {
    autoDownload?: boolean | null;
};

// From music/types.go
export type MusicAddAlbumInput = {
    artistId: string;
    musicBrainzId?: string;
    title: string;
    year?: number;
    monitored?: boolean;
    profileId?: string;
    rootId?: string;
};

// From music/types.go
export type MusicAddArtistInput = {
    musicBrainzId?: string;
    name?: string;
    monitored?: boolean;
    monitorOption?: string;
    profileId?: string;
    rootId?: string;
};

// From music/types.go
export type MusicAlbum = {
    id: string;
    artistId: string;
    artistName: string;
    musicBrainzId: string;
    editionId?: string; // The MusicBrainz release the tracklist comes from; empty means the first official one.
    title: string;
    year: number;
    releaseDate: string;
    type: string;
    monitored: boolean;
    profileId: string;
    rootId: string;
    tracks: MusicTrack[] | null;
    files: MusicFile[] | null;
    format: string;
    score: number;
    size: number;
    coverPath: string;
    status: string;
    error: string;
    addedAt: string;
    updatedAt: string;
    lastSearchAt: string | null;
};

// From music/types.go
export type MusicAlbumMonitorInput = {
    monitored: boolean;
    profileId?: string;
};

// From music/playback.go
// AlbumPlayback names the Jellyfin items that play an album and its tracks.
export type MusicAlbumPlayback = {
    albumId: string;
    itemId: string;
    tracks: MusicTrackPlayback[] | null;
};

// From music/types.go
export type MusicAlbumResult = {
    musicBrainzId: string;
    title: string;
    artistName: string;
    artistId: string;
    year: number;
    type: string;
    score: number;
    inLibrary?: boolean;
};

// From music/types.go
export type MusicArtist = {
    id: string;
    musicBrainzId: string;
    name: string;
    sortName: string;
    disambiguation: string;
    country: string;
    type: string;
    monitored: boolean;
    monitorOption: string;
    profileId: string;
    rootId: string;
    albums?: MusicAlbum[];
    status: string;
    error: string;
    addedAt: string;
    updatedAt: string;
    lastSearchAt: string | null;
    lastRefreshAt: string | null;
};

// From music/playback.go
export type MusicArtistPlayback = {
    albums: MusicAlbumPlayback[] | null;
};

// From music/types.go
export type MusicArtistResult = {
    musicBrainzId: string;
    name: string;
    sortName: string;
    disambiguation: string;
    country: string;
    type: string;
    score: number;
    inLibrary?: boolean;
};

// From music/automation.go
// AutomaticResult is the release an automatic album search grabbed, or why it grabbed none.
export type MusicAutomaticResult = {
    grabbed: MusicRelease | null;
    job?: DownloadsJob;
    considered: number;
    reason?: string;
};

// From music/types.go
export type MusicCalendarEntry = {
    id: string;
    albumId: string;
    artistId: string;
    title: string;
    artistName: string;
    releaseDate: string;
    type: string;
    status: string;
    error?: string;
    // Cover is the album cover route, empty when the album has neither a cover file nor a MusicBrainz ID to fetch one.
    cover?: string;
};

// From music/types.go
export type MusicCandidate = {
    path: string;
    size: number;
    artist: string;
    album: string;
    year: number;
    discs: number;
    tracks: number;
    format: string;
    bitrateKbps: number;
    matchedAlbumId?: string;
    inLibrary?: boolean;
    error?: string;
};

// From music/types.go
export type MusicConfig = {
    rootFolders: MusicRootFolder[] | null;
    folderTemplate: string;
    fileTemplate: string;
    importMode: string;
    ffprobePath: string;
    musicBrainzURL: string;
    musicBrainzRateMs: number;
    coverArtURL: string;
    pollMinutes: number;
    searchHours: number;
    retryFailed: boolean;
    qualityProfiles: MusicQualityProfile[] | null;
    defaultProfileId: string;
    // Computed fields describe the running environment; they are not stored.
    musicBrainzReady: boolean;
    ffprobeAvailable: boolean;
};

// From music/types.go
export type MusicConnectionTests = {
    musicBrainz: MusicTestResult;
    indexer: MusicTestResult;
    ffprobe: MusicTestResult;
};

// From music/types.go
export type MusicDecision = {
    format: string;
    bitrateKbps: number;
    lossless: boolean;
    media: string;
    score: number;
    rank: number;
    allowed: boolean;
    upgrade: boolean;
    reasons: string[] | null;
    // Overridable is false when Grab refuses the release even with override.
    overridable: boolean;
};

// From music/types.go
export type MusicDiscoverResult = {
    artists: MusicArtistResult[] | null;
    albums: MusicAlbumResult[] | null;
};

// From music/types.go
export type MusicFile = {
    rootId: string;
    path: string;
    size: number;
    format: string;
    bitrateKbps: number;
    lossless: boolean;
    score: number;
    disc: number;
    number: number;
    trackTitle: string;
    importedAt: string;
    missing?: boolean;
};

// From music/playback.go
// HeldAlbum pairs a library album with one Jellyfin album item that holds its files.
export type MusicHeldAlbum = {
    albumId: string;
    artistId: string;
    itemId: string;
};

// From music/types.go
export type MusicHistory = {
    id: number;
    albumId: string;
    artistId: string;
    albumTitle: string;
    artistName: string;
    type: string;
    message: string;
    createdAt: string;
};

// From music/types.go
export type MusicImportInput = {
    rootId?: string;
    path: string;
    albumId?: string;
};

// From music/playback.go
export type MusicLibraryPlayback = {
    albums: MusicHeldAlbum[] | null;
};

// From music/types.go
export type MusicMonitorInput = {
    monitored: boolean;
    monitorOption?: string;
};

// From music/types.go
// QualityProfile lists formats in preference order; the first format is the cutoff origin.
export type MusicQualityProfile = {
    id: string;
    name: string;
    formats: string[] | null;
    losslessOnly: boolean;
    minBitrateKbps: number;
    minMB: number;
    maxMB: number;
    cutoff: string;
    upgrade: boolean;
};

// From music/types.go
export type MusicRelease = {
    id: string;
    protocol?: string;
    source?: string;
    seeders?: number;
    title: string;
    size: number;
    published: string;
    artist: string;
    album: string;
    year: number;
    decision: MusicDecision;
    error?: string;
};

// From music/types.go
export type MusicRenameFile = {
    from: string;
    to: string;
};

// From music/types.go
export type MusicRenameResult = {
    files: MusicRenameFile[] | null;
    applied: boolean;
};

// From music/types.go
export type MusicRootFolder = {
    id: string;
    path: string;
};

// From music/types.go
export type MusicSyncResult = {
    searched: number;
    queued: number;
    imported: number;
    refreshed: number;
};

// From music/types.go
export type MusicTestResult = {
    ok: boolean;
    error?: string;
};

// From music/types.go
export type MusicTrack = {
    id: string;
    musicBrainzId: string;
    disc: number;
    number: number;
    title: string;
    artist: string;
    durationMs: number;
    file?: MusicTrackFile;
    missing?: boolean;
};

// From music/types.go
export type MusicTrackFile = {
    rootId: string;
    path: string;
    size: number;
    format: string;
    bitrateKbps: number;
    lossless: boolean;
    score: number;
    importedAt: string;
    missing?: boolean;
};

// From music/playback.go
export type MusicTrackPlayback = {
    // TrackID is absent when the file belongs to no tracklist entry.
    trackId?: string;
    path: string;
    disc: number;
    number: number;
    itemId: string;
};

// From operations/about.go
export type OperationsAboutView = {
    version: string;
    commit?: string;
    buildDate?: string;
    goVersion: string;
    os: string;
    arch: string;
    docker: boolean;
    startedAt: string;
    uptimeSeconds: number;
    databasePath: string;
    databaseBytes: number;
    sqliteVersion: string;
    schemaVersion: number;
    lastBackupAt?: string;
    dataDir: string;
    configDir: string;
};

// From operations/store.go
export type OperationsAlertEventRecord = {
    id: number;
    name: string;
    firing: boolean;
    severity: "critical" | "info" | "warning";
    message?: string;
    value: number;
    at: string;
};

// From operations/api.go
export type OperationsAlertRuleView = {
    name: string;
    enabled: boolean;
    severity: "critical" | "info" | "warning";
    thresholds: OperationsThresholdView;
};

// From operations/api.go
export type OperationsAlertStateView = {
    name: string;
    enabled: boolean;
    severity: "critical" | "info" | "warning";
    thresholds: OperationsThresholdView;
    firing: boolean;
    value: number;
    message?: string;
    since?: string;
};

// From operations/api.go
export type OperationsAlertsConfigInput = {
    rules?: OperationsAlertsConfigInputRules[] | null;
    webhook?: OperationsAlertsConfigInputWebhook;
};

// From operations/api.go
export type OperationsAlertsConfigInputRules = {
    name: string;
    enabled: boolean;
    severity: "critical" | "info" | "warning";
    thresholds: OperationsThresholdView;
};

// From operations/api.go
export type OperationsAlertsConfigInputWebhook = {
    enabled?: boolean | null;
    url?: string | null;
    headerName?: string | null;
    secret?: string | null;
    timeoutSeconds?: number | null;
    minimumIntervalSeconds?: number | null;
    notifyRecovery?: boolean | null;
};

// From operations/api.go
export type OperationsAlertsSummaryView = {
    firing: number;
    total: number;
};

// From operations/backup.go
export type OperationsBackup = {
    id: string;
    createdAt: string;
    origin: string;
    formatVersion: number;
    schemaVersion: number;
    bytes: number;
    databaseBytes: number;
    filesBytes: number;
    databaseSha256: string;
    verified: boolean;
    serverVersion?: string;
    included: string[] | null;
    excluded: string[] | null;
    rollbackFor?: string;
    problem?: string;
};

// From operations/backup.go
export type OperationsBackupConfig = {
    scheduleEnabled: boolean;
    intervalHours: number;
    retentionCount: number;
};

// From operations/api.go
export type OperationsBackupsSummaryView = {
    scheduleEnabled: boolean;
    intervalHours: number;
    retentionCount: number;
    count: number;
    lastCreatedAt?: string;
};

// From operations/operations.go
// Connection is the last outcome of calls to one external service since the server started.
export type OperationsConnection = {
    kind: string;
    name: string;
    ok: boolean;
    message?: string;
    checkedAt: string;
    since: string;
};

// From operations/api.go
export type OperationsDownloadsView = {
    queued: number;
    active: number;
    paused: number;
    failed: number;
    bytesDone: number;
    bytesTotal: number;
};

// From operations/store.go
export type OperationsEventRecord = {
    id: number;
    at: string;
    kind: string;
    severity: "critical" | "info" | "warning";
    source?: string;
    message?: string;
    ref?: string;
};

// From operations/api.go
export type OperationsFailuresView = {
    downloadFailures: number;
    importErrors: number;
    providerFailures: number;
};

// From operations/api.go
// healthView is one overall state, healthy, degraded or failing, with the reasons for it.
export type OperationsHealthView = {
    state: string;
    reasons: string[] | null;
};

// From operations/self_update.go
export type OperationsInstallUpdateInput = {
    version?: string;
};

// From operations/jobs.go
export type OperationsJobRun = {
    trigger: string;
    startedAt: string;
    durationMs: number;
    error?: string;
};

// From operations/jobs.go
export type OperationsJobView = {
    name: string;
    title: string;
    detail: string;
    intervalSeconds: number;
    running: boolean;
    nextRunAt?: string;
    runs: OperationsJobRun[] | null;
};

// From operations/api.go
export type OperationsLibraryView = {
    movies: number;
    series: number;
    episodes: number;
    artists: number;
    albums: number;
    tracks: number;
};

// From operations/logs.go
export type OperationsLogConfig = {
    level: "debug" | "error" | "info" | "warn";
    maxFileSizeMb: number;
    retentionFiles: number;
    retentionDays: number;
};

// From operations/logs.go
export type OperationsLogsView = {
    config: OperationsLogConfig;
    file?: string;
    fileCount: number;
    diskBytes: number;
    components: string[] | null;
    entries: ApplogEntry[] | null;
};

// From operations/monitor.go
// PathStorage is the space on the filesystem holding one folder Constellarr writes to.
export type OperationsPathStorage = {
    label: string;
    path: string;
    freeBytes: number;
    totalBytes: number;
    usedPercent: number;
    known: boolean;
    low: boolean;
};

// From operations/operations.go
// ProviderState is a provider whose last call failed; it stays listed until a call to it succeeds.
export type OperationsProviderState = {
    name: string;
    message: string;
    since: string;
};

// From operations/updates.go
// Release is one published GitHub release.
export type OperationsRelease = {
    version: string;
    name: string;
    publishedAt: string;
    notes: string;
    url: string;
    prerelease: boolean;
    manualStep: boolean;
};

// From operations/restore.go
export type OperationsRestorePlan = {
    backup: OperationsBackup;
    liveRestoreEnabled: boolean;
    quiesceConfigured: boolean;
    checksumVerified: boolean;
    schemaCompatible: boolean;
    currentSchemaVersion: number;
    willCreateRollbackBackup: boolean;
    requiresRestart: boolean;
    autoRestart: boolean;
    warnings?: string[];
};

// From operations/restore.go
export type OperationsRestoreResult = {
    backupId: string;
    rollbackBackupId?: string;
    restartRequired: boolean;
    autoRestart: boolean;
    durationSeconds: number;
    notes?: string[];
};

// From operations/api.go
export type OperationsStatusView = {
    health: OperationsHealthView;
    database: string;
    startedAt: string;
    storage: OperationsStorageView;
    downloads: OperationsDownloadsView;
    torrents: OperationsTorrentsView;
    library: OperationsLibraryView;
    failures: OperationsFailuresView;
    connections: OperationsConnection[] | null;
    providers: OperationsProviderState[] | null;
    alerts: OperationsAlertsSummaryView;
    backups: OperationsBackupsSummaryView;
    metricsPath: string;
};

// From operations/api.go
export type OperationsStorageView = {
    freeBytes: number;
    totalBytes: number;
    usedPercent: number;
    known: boolean;
    downloadBytes: number;
    downloadHold?: string;
    paths: OperationsPathStorage[] | null;
};

// From operations/alerts.go
export type OperationsThresholdView = {
    minimumFreeBytes: number;
    minimumFreePercent: number;
    windowMinutes: number;
    threshold: number;
    stuckMinutes: number;
    failures: number;
};

// From operations/api.go
export type OperationsTorrentsView = {
    queued: number;
    active: number;
    seeding: number;
    paused: number;
    failed: number;
    bytesDone: number;
    bytesTotal: number;
};

// From operations/self_update.go
export type OperationsUpdateInstallView = {
    stage: "backing_up" | "completed" | "downloading" | "failed" | "idle" | "restarting" | "switching" | "unpacking" | "verifying";
    targetVersion?: string;
    fromVersion?: string;
    backupId?: string;
    message?: string;
    startedAt?: string;
    finishedAt?: string;
};

// From operations/updates.go
export type OperationsUpdatesView = {
    channel: string;
    currentVersion: string;
    install: string;
    arch: string;
    latest?: OperationsRelease;
    updateAvailable: boolean;
    manualSteps?: OperationsRelease[];
    checkedAt?: string;
    message?: string;
    installStatus?: OperationsUpdateInstallView;
};

// From operations/webhook.go
export type OperationsWebhookView = {
    enabled: boolean;
    url: string;
    headerName: string;
    secretConfigured: boolean;
    timeoutSeconds: number;
    minimumIntervalSeconds: number;
    notifyRecovery: boolean;
};

// From quality/types.go
export type QualityDecision = {
    details: QualityDetails;
    score: number;
    rank: number;
    allowed: boolean;
    upgrade: boolean;
    reasons: string[] | null;
};

// From quality/types.go
export type QualityDetails = {
    quality: string;
    resolution: number;
    source: string;
    codec: string;
    audio: string;
    hdr: string;
    language: string;
    group: string;
    edition: string;
    proper: boolean;
};

// From quality/types.go
export type QualityProfile = {
    id: string;
    name: string;
    qualities: string[] | null;
    cutoff: string;
    upgrade: boolean;
    minMB: number;
    maxMB: number;
    language: string;
    minScore: number;
    cutoffScore: number;
    rules: QualityRule[] | null;
};

// From quality/types.go
export type QualityRule = {
    name: string;
    pattern: string;
    score: number;
    required: boolean;
    negate: boolean;
};

// From subtitles/types.go
// AIConfig holds the translation switch and budgets; the endpoint fields come from the shared AI provider and are never stored.
export type SubtitlesAIConfig = {
    enabled: boolean;
    baseURL?: string;
    apiKey?: string;
    model?: string;
    timeoutSeconds: number;
    maxTokens: number;
    maxRequests: number;
    maxTotalTokens: number;
    maxCharacters: number;
    temperature: number;
    overrideExisting: boolean;
    // AutoTranslate saves a machine translation, without review, for a wanted language automatic searches keep missing.
    autoTranslate: boolean;
    // AutoDailyLimit caps the automatic translations queued per UTC day.
    autoDailyLimit: number;
};

// From subtitles/types.go
// Attention is the subtitle work Home asks a person to look at.
export type SubtitlesAttention = {
    review: number;
    reviewVideo?: SubtitlesVideo;
    failed: SubtitlesFailedJob[] | null;
};

// From subtitles/types.go
// Config is the persisted subtitle service configuration.
export type SubtitlesConfig = {
    enabled: boolean;
    autoSearch: boolean;
    autoDownload: boolean;
    autoSync: boolean;
    embeddedSubtitles: boolean;
    scanMinutes: number;
    searchIntervalHours: number;
    retryMinutes: number;
    cutoffScore: number;
    // UpgradeDays keeps searching daily for a better match after a provider download without a hash match. Zero turns it off.
    upgradeDays: number;
    providerTimeoutSeconds: number;
    defaultProfileId: string;
    providers: SubtitlesProvider[] | null;
    sync: SubtitlesSyncConfig;
    ai: SubtitlesAIConfig;
};

// From subtitles/types.go
// DownloadRequest asks to download one provider result.
export type SubtitlesDownloadRequest = {
    providerId: string;
    fileId: string;
    language?: string;
    forced?: boolean;
    hi?: boolean;
    fileName?: string;
    score?: number;
    matchedBy?: string;
};

// From subtitles/types.go
// EpisodeSubtitles is the subtitle state of one episode with a file.
export type SubtitlesEpisodeSubtitles = {
    videoId: string;
    sidecars: SubtitlesSidecar[] | null;
    embedded: SubtitlesStream[] | null;
    wanted: SubtitlesWanted[] | null;
};

// From subtitles/types.go
// ExtractRequest describes embedded stream extraction; Forced and HI override the stream tags.
export type SubtitlesExtractRequest = {
    streamIndex: number;
    language?: string;
    preview?: boolean;
    forced?: boolean | null;
    hi?: boolean | null;
};

// From subtitles/types.go
// FailedJob is a failed subtitle job with its video.
export type SubtitlesFailedJob = {
    job: SubtitlesJob;
    video: SubtitlesVideo;
};

// From subtitles/types.go
// Hearing is how a language treats hearing-impaired subtitles: require and avoid filter results, prefer ranks them first.
export type SubtitlesHearing = "any" | "avoid" | "prefer" | "require";

// From subtitles/types.go
// HistoryEntry is one durable subtitle action record.
export type SubtitlesHistoryEntry = {
    id: number;
    kind: string;
    videoId: string;
    action: string;
    language: string;
    message: string;
    createdAt: string;
};

// From subtitles/types.go
// Job is a durable background operation.
export type SubtitlesJob = {
    id: string;
    kind: string;
    videoKind: string;
    videoId: string;
    language: string;
    status: string;
    progress: number;
    detail: string;
    error: string;
    result?: SubtitlesJobResult;
    createdAt: string;
    updatedAt: string;
};

// From subtitles/types.go
// JobResult is the structured outcome of a finished job.
export type SubtitlesJobResult = {
    // Sync is the timing mode applied: offset, fps, audio, reference or advanced.
    sync?: string;
    offsetSeconds?: number;
    scale?: number;
    cues?: number;
    track?: number;
    outputId?: string;
    // SyncSkipped explains why a provider download kept its original timing.
    syncSkipped?: string;
};

// From subtitles/types.go
// LanguagePreference describes one wanted language of a profile, or one variant to search for.
export type SubtitlesLanguagePreference = {
    code: string;
    // Forced also wants a forced-only (foreign parts) sidecar.
    forced: boolean;
    hearingImpaired: SubtitlesHearing;
};

// From subtitles/types.go
// Output is a proposed subtitle awaiting review and application.
export type SubtitlesOutput = {
    id: string;
    jobId: string;
    videoKind: string;
    videoId: string;
    language: string;
    forced: boolean;
    hi: boolean;
    format: string;
    originPath: string;
    targetPath: string;
    payload?: string;
    status: string;
    detail: string;
    createdAt: string;
    appliedAt: string | null;
};

// From subtitles/types.go
// Profile is a reusable set of desired subtitle languages with a cutoff.
export type SubtitlesProfile = {
    id: string;
    name: string;
    languages: SubtitlesLanguagePreference[] | null;
    // Cutoff stops automatic searching once this many languages are satisfied; zero means all.
    cutoff: number;
    // SkipAudioLanguages stops wanting the plain subtitle of a language the video's tagged audio already has.
    skipAudioLanguages: boolean;
};

// From subtitles/types.go
// Provider is one subtitle provider account; its type declares the settings, and secret settings are write-only.
export type SubtitlesProvider = {
    id: string;
    name: string;
    type: string;
    enabled: boolean;
    settings: Record<string, string> | null;
    // SecretsSet names the secret settings that hold a stored value; computed for responses and ignored on save.
    secretsSet?: string[];
};

// From subtitles/provider.go
// ProviderField is one setting a provider type declares.
export type SubtitlesProviderField = {
    key: string;
    label: string;
    secret: boolean;
    required: boolean;
    // Default fills a blank value when the provider is saved.
    default?: string;
};

// From subtitles/types.go
// ProviderStatus reports provider health without exposing credentials.
export type SubtitlesProviderStatus = {
    providerId: string;
    name: string;
    type: string;
    configured: boolean;
    enabled: boolean;
    lastError?: string;
    rateLimited?: boolean;
    quotaRemaining?: number;
    quotaReset?: string;
    // PausedUntil is when automatic and manual searches use the provider again after a quota or rate limit.
    pausedUntil?: string;
    pauseReason?: string;
};

// From subtitles/types.go
// ProviderTest is the result of a provider connectivity check.
export type SubtitlesProviderTest = {
    providerId: string;
    name: string;
    ok: boolean;
    error?: string;
    message?: string;
};

// From subtitles/provider.go
// ProviderType declares one kind of subtitle provider, what it covers, and its settings.
export type SubtitlesProviderType = {
    id: string;
    name: string;
    description: string;
    movies: boolean;
    tv: boolean;
    fields: SubtitlesProviderField[] | null;
};

// From subtitles/types.go
// Result is one provider search result.
export type SubtitlesResult = {
    providerId: string;
    providerName: string;
    fileId: string;
    subtitleId: string;
    language: string;
    format: string;
    forced: boolean;
    hi: boolean;
    fps: number;
    downloads: number;
    rating: number;
    release: string;
    fileName: string;
    // MatchedBy is hash, release or title: how closely the result is known to fit the video file.
    matchedBy: string;
    score: number;
};

// From subtitles/types.go
// SearchMissingRequest names a movie, or a series and optionally one of its seasons.
export type SubtitlesSearchMissingRequest = {
    movieId?: string;
    seriesId?: string;
    season?: number | null;
};

// From subtitles/types.go
// SearchOutcome is a provider search with per-provider warnings; Removed holds results a person removed from this video.
export type SubtitlesSearchOutcome = {
    results: SubtitlesResult[] | null;
    removed: SubtitlesResult[] | null;
    warnings: string[] | null;
};

// From subtitles/types.go
// Sidecar is one subtitle file stored next to a catalog video.
export type SubtitlesSidecar = {
    kind: string;
    videoId: string;
    path: string;
    language: string;
    format: string;
    forced: boolean;
    hi: boolean;
    source: string;
    size: number;
    // Score and MatchedBy record how a provider download matched the video when it was chosen.
    score?: number;
    matchedBy?: string;
    // ProviderID and FileID name the provider file a download came from, kept through retiming.
    providerId?: string;
    fileId?: string;
    // SyncOffset is the shift automatic timing applied, and FramerateCorrected whether it also rescaled the cues.
    syncOffsetSeconds?: number;
    framerateCorrected?: boolean;
    updatedAt: string;
};

// From subtitles/types.go
// Stream describes one embedded media stream for the UI.
export type SubtitlesStream = {
    index: number;
    type: string;
    codec: string;
    language: string;
    title: string;
    forced: boolean;
    hi: boolean;
    default: boolean;
    channels?: number;
    // FPS is the frame rate of a video stream.
    fps?: number;
};

// From subtitles/types.go
// SyncConfig bounds helper execution and alignment quality.
export type SubtitlesSyncConfig = {
    helperPath: string;
    ffmpegPath: string;
    timeoutSeconds: number;
    maxOffsetSeconds: number;
    minScore: number;
    qualityMaxOffsetSeconds: number;
    maxFramerateDeviation: number;
    vad: string;
    audioReferenceSeconds: number;
    maxEmbeddedStreamIndex: number;
};

// From subtitles/types.go
// SyncRequest describes a subtitle timing job. Advanced mode always stages a preview.
export type SubtitlesSyncRequest = {
    path: string;
    mode: string;
    offsetSeconds?: number;
    fpsFrom?: number;
    fpsTo?: number;
    referencePath?: string;
    // AudioStream is an embedded stream index; nil and negative values mean automatic.
    audioStream?: number | null;
    maxOffsetSeconds?: number;
    minScore?: number;
    noFixFramerate?: boolean;
    goldenSectionSearch?: boolean;
    vad?: string;
    preview?: boolean;
};

// From subtitles/types.go
// SyncResult reports the applied alignment.
export type SubtitlesSyncResult = {
    mode: string;
    offsetSeconds: number;
    scale: number;
    score: number;
    outputId?: string;
    path?: string;
    changed: boolean;
    detail: string;
};

// From subtitles/types.go
// TranslateRequest describes an AI translation of one sidecar.
export type SubtitlesTranslateRequest = {
    path: string;
    language: string;
    sourceLanguage?: string;
    apply?: boolean;
};

// From subtitles/types.go
// TranslateResult reports a finished translation.
export type SubtitlesTranslateResult = {
    outputId: string;
    cues: number;
    tokens: number;
    requests: number;
    language: string;
    applied: boolean;
    sidecarPath?: string;
};

// From subtitles/types.go
// TryAnotherResult is the download queued in place of a removed subtitle, or why there is none.
export type SubtitlesTryAnotherResult = {
    job?: SubtitlesJob;
    message: string;
};

// From subtitles/types.go
// UploadRequest installs a subtitle file chosen by the user; Data travels base64-encoded in JSON.
export type SubtitlesUploadRequest = {
    fileName: string;
    data: string;
    language: string;
    forced?: boolean;
    hi?: boolean;
};

// From subtitles/types.go
// Video is a catalog-owned video file resolved through the movie or TV services.
export type SubtitlesVideo = {
    kind: string;
    id: string;
    title: string;
    seriesId?: string;
    seriesTitle?: string;
    year: number;
    imdbId: string;
    seriesImdbId?: string;
    season?: number;
    episode?: number;
    rootId: string;
    path: string;
    size: number;
};

// From subtitles/service.go
// VideoDetail is one video with its subtitle state and recent history.
export type SubtitlesVideoDetail = {
    video: SubtitlesVideo;
    sidecars: SubtitlesSidecar[] | null;
    wanted: SubtitlesWanted[] | null;
    outputs: SubtitlesOutput[] | null;
    history: SubtitlesHistoryEntry[] | null;
    // Jobs is the queued and running subtitle work for this video.
    jobs: SubtitlesJob[] | null;
    // Profile is the language profile in effect, or none when the title turned subtitles off.
    profileId: string;
    languages: SubtitlesLanguagePreference[] | null;
    // Monitored is derived from the title selection for older clients.
    monitored: boolean;
};

// From subtitles/types.go
// Wanted is the search state of one wanted language variant. Status translated means only a machine translation
// covers it: it counts as present, and searches continue for a provider subtitle to replace it.
export type SubtitlesWanted = {
    kind: string;
    videoId: string;
    language: string;
    forced: boolean;
    hi: boolean;
    status: string;
    attempts: number;
    lastAttemptAt: string | null;
    nextAttemptAt: string | null;
    error: string;
};

// From subtitles/types.go
// WantedPage is one page of titles missing subtitles with the total across all pages.
export type SubtitlesWantedPage = {
    items: SubtitlesWantedTitle[] | null;
    total: number;
};

// From subtitles/types.go
// WantedTitle is one video still missing wanted languages; Wanted holds only those missing variants.
export type SubtitlesWantedTitle = {
    video: SubtitlesVideo;
    wanted: SubtitlesWanted[] | null;
};

// From torrents/api.go
// addBody adds a torrent from a magnet link, a base64 .torrent file, or a Torznab search result.
export type TorrentsAddBody = {
    magnet?: string;
    torrent?: string;
    filename?: string;
    sourceId?: string;
    resultId?: string;
    source?: string;
    releaseId?: string;
    title?: string;
};

// From torrents/types.go
export type TorrentsDetail = {
    job: TorrentsJob;
    peers: TorrentsPeer[] | null;
    extracted?: TorrentsFile[];
};

// From torrents/private_catalog.go
export type TorrentsFieldOption = {
    // empty interface{} type, falling back to unknown
    value: unknown;
    name: string;
};

// From torrents/types.go
export type TorrentsFile = {
    name: string;
    size: number;
    done: number;
    url?: string;
};

// From torrents/types.go
export type TorrentsHealth = {
    ok: boolean;
    started: boolean;
    listenPort: number;
    dhtEnabled: boolean;
    pexEnabled: boolean;
    activeJobs: number;
    queuedJobs: number;
    failedJobs: number;
    processingJobs: number;
    error?: string;
};

// From torrents/types.go
export type TorrentsJob = {
    id: string;
    infoHash: string;
    name: string;
    title?: string;
    releaseId?: string;
    source: "magnet" | "file" | "torznab";
    status: "cancelled" | "checking" | "completed" | "downloading" | "failed" | "metadata" | "paused" | "queued" | "seeding";
    private: boolean;
    bytesDone: number;
    bytesTotal: number;
    uploaded: number;
    downloadRate: number;
    uploadRate: number;
    ratio: number;
    peers: number;
    seeds: number;
    piecesDone: number;
    piecesTotal: number;
    etaSeconds: number;
    sourceId?: string;
    seedRatioLimit: number;
    seedTimeLimitMinutes: number;
    seedRule: "both" | "either";
    // Where each limit comes from: torrent, source or default.
    seedRatioFrom: string;
    seedTimeFrom: string;
    seedingElapsedSeconds: number;
    addedAt: string;
    updatedAt: string;
    completedAt?: string;
    error?: string;
    files: TorrentsFile[] | null;
    processing?: TorrentsProcessing;
    // Link is the library item the job was grabbed for; nil for a torrent added by hand.
    link?: DownloadsLink;
    // QueuePosition is the place a user gave the job; jobs without one follow in the order they were added.
    queuePosition?: number;
};

// From torrents/private_catalog.go
export type TorrentsLoginField = {
    name: string;
    label: string;
    type: string;
    helpText?: string;
    options?: TorrentsFieldOption[];
    // empty interface{} type, falling back to unknown
    value?: unknown;
};

// From torrents/types.go
export type TorrentsPeer = {
    address: string;
    client?: string;
    direction: string;
    progress: number;
};

// From torrents/private_catalog.go
export type TorrentsPrivateEntry = {
    id: string;
    name: string;
    description: string;
    language: string;
    privacy: string;
};

// From torrents/processing.go
// Processing reports archive extraction state for a completed torrent.
export type TorrentsProcessing = {
    state: "pending" | "running" | "completed" | "failed" | "skipped";
    error?: string;
};

// From torrents/public_catalog.go
export type TorrentsPublicCatalog = {
    entries: TorrentsPublicCatalogEntry[] | null;
    stale: boolean;
};

// From torrents/public_catalog.go
export type TorrentsPublicCatalogEntry = {
    id: string;
    name: string;
    description: string;
    language: string;
    website: string;
    categories: string[] | null;
    direct: boolean;
};

// From torrents/types.go
export type TorrentsSearchError = {
    source: string;
    error: string;
};

// From torrents/types.go
export type TorrentsSearchResponse = {
    results: TorrentsSearchResult[] | null;
    errors?: TorrentsSearchError[];
};

// From torrents/types.go
export type TorrentsSearchResult = {
    id: string;
    sourceId: string;
    source: string;
    title: string;
    size: number;
    seeders: number;
    leechers: number;
    published?: string;
    category?: string;
    magnet?: string;
};

// From torrents/types.go
export type TorrentsSettings = {
    directory: string;
    listenPort: number;
    dhtEnabled: boolean;
    pexEnabled: boolean;
    maxActiveJobs: number;
    downloadLimitKBps: number;
    uploadLimitKBps: number;
    seedRatioLimit: number;
    seedTimeLimitMinutes: number;
    privateSeedRatioLimit: number;
    privateSeedTimeLimitMinutes: number;
    restartRequired?: boolean;
};

// From torrents/api.go
export type TorrentsSettingsBody = {
    listenPort: number;
    dhtEnabled: boolean;
    pexEnabled: boolean;
    maxActiveJobs: number;
    downloadLimitKBps: number;
    uploadLimitKBps: number;
    seedRatioLimit: number;
    seedTimeLimitMinutes: number;
    // Omitted private limits keep the stored private-tracker rule.
    privateSeedRatioLimit?: number | null;
    privateSeedTimeLimitMinutes?: number | null;
};

// From torrents/types.go
export type TorrentsSource = {
    managed?: boolean;
    definitionId?: string;
    id: string;
    name: string;
    url: string;
    categories: number[] | null;
    enabled: boolean;
    apiKeyConfigured: boolean;
    caps?: string[];
    // Seed limit overrides for torrents from this source; nil follows the defaults.
    seedRatioLimit: number | null;
    seedTimeLimitMinutes: number | null;
    minSeeders: number;
    rssCheckedAt?: string;
    rssRetryAt?: string;
    rssError?: string;
};

// From torrents/api.go
export type TorrentsSourceBody = {
    definitionId?: string;
    name: string;
    url?: string;
    apiKey?: string;
    categories?: number[] | null;
    enabled: boolean;
    seedRatioLimit?: number | null;
    seedTimeLimitMinutes?: number | null;
    minSeeders?: number | null;
};

// From torrents/types.go
export type TorrentsSourceTest = {
    ok: boolean;
    caps: string[] | null;
    error?: string;
};

// From transferpolicy/policy.go
export type TransferpolicyConfig = {
    paused: boolean;
    timezone: string;
    connectionMbps: number;
    limit: TransferpolicyLimit;
    scheduleEnabled: boolean;
    outsideSchedule: "normal" | "paused";
    windows: TransferpolicyWindow[] | null;
};

// From transferpolicy/policy.go
// Effective is the resolved policy at an instant; a zero LimitBytesPerSecond means unlimited and a paused policy holds transfers.
export type TransferpolicyEffective = {
    paused: boolean;
    reason: string;
    limitBytesPerSecond: number;
    nextChange?: string;
    held?: boolean;
};

// From transferpolicy/policy.go
// Limit caps transfer speed; kbps is KiB/s and percent is of the entered connection speed.
export type TransferpolicyLimit = {
    mode: "kbps" | "percent" | "unlimited";
    value: number;
};

// From transferpolicy/policy.go
export type TransferpolicySnapshot = {
    config: TransferpolicyConfig;
    effective: TransferpolicyEffective;
};

// From transferpolicy/policy.go
export type TransferpolicyWindow = {
    id: string;
    name: string;
    days: number[] | null;
    start: string;
    end: string;
    action: "full" | "limited" | "paused";
    limit: TransferpolicyLimit;
};

// From tv/types.go
export type TvAddInput = {
    imdbId?: string;
    metadata?: MetadataTitle;
    monitored?: boolean;
    monitorMode?: string;
    // AutoDownload omitted downloads automatically, as series always did before the choice existed.
    autoDownload?: boolean | null;
    profileId?: string;
    subtitleProfileId?: string;
    rootId?: string;
    tags?: string[] | null;
};

// From tv/types.go
export type TvBulkInput = {
    ids: string[] | null;
    monitored?: boolean | null;
    monitorMode?: string | null;
    profileId?: string | null;
    rootId?: string | null;
    tags?: string[] | null;
};

// From tv/types.go
export type TvCalendarEntry = Omit<TvEpisode, "seriesId"> & {
    seriesId: string;
    seriesIMDbId: string;
    seriesTitle: string;
    poster: string;
};

// From tv/types.go
export type TvCandidate = {
    path: string;
    size: number;
    title: string;
    year: number;
    imdbId: string;
    quality: string;
    season: number;
    episodes: number[] | null;
    airDate: string;
    matchedSeriesId?: string;
    inLibrary?: boolean;
    error?: string;
};

// From tv/types.go
export type TvConfig = {
    rootFolders: MoviesRootFolder[] | null;
    folderTemplate: string;
    fileTemplate: string;
    importMode: string;
    writeNFO: boolean;
    pollMinutes: number;
    searchHours: number;
    retryFailed: boolean;
};

// From tv/types.go
export type TvEpisode = {
    id: string;
    seriesId: string;
    imdbId: string;
    title: string;
    season: number;
    number: number;
    airDate: string;
    airsAt?: string;
    rating: number | null;
    tvmazeId?: number;
    manual?: boolean; // added by hand or by explicit import numbering, until metadata lists it
    monitored: boolean;
    files: MoviesFile[] | null;
    lastSearchAt: string | null;
    error: string;
    status: string;
};

// From tv/types.go
export type TvGrabInput = TvTarget & {
    releaseId: string;
    override?: boolean;
};

// From tv/types.go
export type TvHistory = {
    id: number;
    seriesId: string;
    episodeId: string;
    type: string;
    message: string;
    createdAt: string;
};

// From tv/types.go
export type TvImportInput = {
    rootId: string;
    path: string;
    seriesId: string;
    season?: number;
    episodes?: number[] | null;
};

// From tv/types.go
export type TvMonitorInput = {
    season?: number | null;
    episodeIds?: string[] | null;
    monitored: boolean;
};

// From tv/types.go
export type TvRelease = IndexerRelease & {
    decision: QualityDecision;
    overridable: boolean;
    episodeIds: string[] | null;
    pack: boolean;
};

// From tv/types.go
export type TvSeries = {
    id: string;
    metadata: MetadataTitle;
    monitored: boolean;
    monitorMode: string;
    // AutoDownload lets automation search and grab monitored episodes; reads always set it, and an omitted value keeps the saved choice.
    autoDownload: boolean | null;
    profileId: string;
    // SubtitleProfileID picks the subtitle languages of every episode, later imports included: empty follows the default and movies.NoSubtitles turns subtitles off. Reads always set it; an omitted value keeps the saved choice.
    subtitleProfileId: string | null;
    rootId: string;
    tags: string[] | null;
    addedAt: string;
    updatedAt: string;
    lastRefreshAt: string | null;
    error: string;
    episodes?: TvEpisode[];
    status: string;
    downloaded: number;
    total: number;
    wanted: number;
    // WantedMissing counts wanted episodes without a usable file, including monitored specials, so wanted - wantedMissing is the upgrade count.
    wantedMissing: number;
    // Missing counts aired regular-season episodes without a usable file, monitored or not.
    missing: number;
    // MonitoredSeasons are seasons approved through requests: all their episodes are monitored in addition to MonitorMode, including ones that load later.
    monitoredSeasons?: number[];
};

// From tv/types.go
export type TvTarget = {
    season: number;
    episode: number;
};

// From usenet/usenet.go
// Server is one news server account. Backup accounts get no connections of their own and only serve articles the primaries lack.
export type UsenetServer = {
    id: string;
    name: string;
    host: string;
    port: number;
    tls: boolean;
    username: string;
    password: string;
    connections: number;
    backup: boolean;
    enabled: boolean;
};
