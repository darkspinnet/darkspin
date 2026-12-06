package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/darkspinnet/darkspin/server/chat"
	"github.com/darkspinnet/darkspin/server/diagnostic/dailylog"
	"github.com/darkspinnet/darkspin/server/diagnostic/evidence"
)

const maximumReportSlugSize = 60

type reportManifest struct {
	ClientResults         []clientSessionResult `json:"client_results,omitempty"`
	Version               string                `json:"version"`
	CreatedAt             string                `json:"created_at"`
	Platform              string                `json:"platform"`
	Title                 string                `json:"title"`
	Client                reportClient          `json:"client"`
	ClientError           string                `json:"client_error,omitempty"`
	State                 reportState           `json:"state"`
	Gameplay              chat.BugContext       `json:"gameplay"`
	GameplayError         string                `json:"gameplay_error,omitempty"`
	Files                 []reportFileRecord    `json:"files"`
	NativeCrashErrors     []string              `json:"native_crash_errors,omitempty"`
	LauncherLogError      string                `json:"launcher_log_error,omitempty"`
	RetainedEvidenceError string                `json:"retained_evidence_error,omitempty"`
}

type reportState struct {
	Launcher           string `json:"launcher"`
	Message            string `json:"message,omitempty"`
	Identity           string `json:"identity,omitempty"`
	Auth               string `json:"auth"`
	Server             string `json:"server"`
	Patch              string `json:"patch"`
	Game               string `json:"game"`
	Avatar             string `json:"avatar"`
	AuthError          string `json:"auth_error,omitempty"`
	ServerError        string `json:"server_error,omitempty"`
	PatchError         string `json:"patch_error,omitempty"`
	GameError          string `json:"game_error,omitempty"`
	AvatarError        string `json:"avatar_error,omitempty"`
	LastRun            string `json:"last_run,omitempty"`
	IsLastRunFailure   bool   `json:"is_last_run_failure,omitempty"`
	IsCinematicSkipped bool   `json:"is_cinematic_skipped"`
}

type reportFileRecord struct {
	Name         string `json:"name"`
	OriginalSize int64  `json:"original_size"`
	IncludedSize int64  `json:"included_size"`
	IsTruncated  bool   `json:"is_truncated"`
}

type reportSource struct {
	path       string
	name       string
	isDailyLog bool
}

type ReportResult struct {
	Name      string   `json:"name"`
	Names     []string `json:"names"`
	Directory string   `json:"directory"`
	FileCount int      `json:"fileCount"`
}

// SendReport creates size-limited local archives containing the report title and
// every available ordinary log. Sync Snapshot artifacts are
// excluded because they are separate diagnostic reports. It never uploads the
// bundle or opens another application by itself.
func (a *App) SendReport(title string) (ReportResult, error) {
	result, err := a.sendSessionReport(title, nil)
	if err != nil {
		return ReportResult{}, fmt.Errorf("reportSend: %w", err)
	}
	return result, nil
}

func (a *App) sendSessionReport(title string, session *launcherReportSession) (ReportResult, error) {
	a.reportMu.Lock()
	defer a.reportMu.Unlock()
	title = strings.TrimSpace(title)
	if title == "" {
		return ReportResult{}, errors.New("report title is empty")
	}
	logPath, reportDirectory, err := a.reportPaths()
	if err != nil {
		return ReportResult{}, fmt.Errorf("reportPaths: %w", err)
	}
	reportPath, records, err := a.createSessionReportArchive(logPath, reportDirectory, title, session)
	if err != nil {
		return ReportResult{}, fmt.Errorf("reportCreate: %w", err)
	}
	paths, err := segmentReportArchive(reportPath)
	if err != nil {
		return ReportResult{}, fmt.Errorf("reportSegment: %w", err)
	}
	names := make([]string, 0, len(paths))
	for _, path := range paths {
		names = append(names, filepath.Base(path))
	}
	a.log(fmt.Sprintf("Report ready: %s (%d ZIPs, %d complete diagnostic files)", reportDirectory, len(names), len(records)))
	return ReportResult{
		Name: names[0], Names: names, Directory: reportDirectory,
		FileCount: len(records),
	}, nil
}

func (a *App) reportPaths() (string, string, error) {
	gameDirectory := a.gameDirectory()
	if strings.TrimSpace(gameDirectory) == "" {
		var err error
		gameDirectory, err = executableDirectory()
		if err != nil {
			return "", "", fmt.Errorf("reportBase: %w", err)
		}
	}
	logPath := filepath.Join(gameDirectory, "darkspin", "logs")
	reportDirectory := filepath.Join(gameDirectory, "darkspin", "bugs")
	return logPath, reportDirectory, nil
}

// OpenReportFolder opens the shared directory used by Send Report and /bug.
func (a *App) OpenReportFolder() error {
	_, reportDirectory, err := a.reportPaths()
	if err != nil {
		return fmt.Errorf("reportPaths: %w", err)
	}
	err = os.MkdirAll(reportDirectory, 0o755)
	if err != nil {
		return fmt.Errorf("reportMkdir: %w", err)
	}
	err = revealReportDirectory(reportDirectory)
	if err != nil {
		return fmt.Errorf("reportReveal: %w", err)
	}
	return nil
}

func (a *App) createReportArchive(
	logPath string, reportDirectory string, title string,
) (string, []reportFileRecord, error) {
	path, records, err := a.createSessionReportArchive(logPath, reportDirectory, title, nil)
	if err != nil {
		return "", nil, fmt.Errorf("reportArchive: %w", err)
	}
	return path, records, nil
}

func (a *App) createSessionReportArchive(
	logPath string, reportDirectory string, title string, session *launcherReportSession,
) (string, []reportFileRecord, error) {
	err := os.MkdirAll(reportDirectory, 0o755)
	if err != nil {
		return "", nil, fmt.Errorf("reportMkdir: %w", err)
	}
	createdAt := time.Now().UTC()
	manifest := a.sessionReportManifest(createdAt, title, nil, session)
	a.mu.Lock()
	launcherCtx := a.ctx
	a.mu.Unlock()
	var flushErr error
	if launcherCtx == nil {
		flushErr = errors.New("launcher log flush context unavailable")
	} else {
		flushCtx, flushCancel := context.WithTimeout(launcherCtx, 2*time.Second)
		flushErr = a.logSession.flush(flushCtx)
		flushCancel()
	}
	if flushErr != nil {
		// Still preserve the available diagnostics when a failed disk cannot
		// finish the log. The archive states that its log tail may be incomplete.
		manifest.LauncherLogError = flushErr.Error()
	}
	level := strings.TrimSpace(manifest.Gameplay.Mission.Label)
	if level == "" {
		level = strings.TrimSpace(manifest.Gameplay.LocationLabel)
	}
	if level == "" {
		level = "unknown-level"
	}
	reportName := fmt.Sprintf(
		"%s-%s-%s-%s.zip", reportSlug(title), reportSlug(level), Version,
		createdAt.Format("20060102T150405.000000000Z"),
	)
	if manifest.Client.IsModded {
		reportName = "mod-" + reportName
	}
	reportPath := filepath.Join(reportDirectory, reportName)
	w, err := os.CreateTemp(reportDirectory, ".darkspin-report-*.zip")
	if err != nil {
		return "", nil, fmt.Errorf("reportTemp: %w", err)
	}
	temporaryPath := w.Name()
	isComplete := false
	defer func() {
		if !isComplete {
			_ = os.Remove(temporaryPath)
		}
	}()

	archive := zip.NewWriter(w)
	records := make([]reportFileRecord, 0, 5)
	reportTitle := title
	if manifest.Client.IsModded {
		reportTitle = "[MODDED GAME]\nMods: " + strings.Join(manifest.Client.ModNames, ", ") + "\n" + title
	}
	if manifest.Client.ServerAddress != "" {
		reportTitle += fmt.Sprintf("\nServer address: %s\nRemote connection: %t",
			manifest.Client.ServerAddress, manifest.Client.IsRemoteConnection)
	}
	err = addReportText(archive, reportTitle, manifest.Gameplay)
	if err != nil {
		_ = archive.Close()
		_ = w.Close()
		return "", nil, fmt.Errorf("reportText: %w", err)
	}
	sources, err := reportSources(logPath, !manifest.Client.IsModded && !manifest.Client.IsRemoteConnection)
	if err == nil && manifest.Client.IsModded {
		sources, err = modReportSources(logPath, sources, !manifest.Client.IsRemoteConnection)
	}
	if err != nil {
		_ = archive.Close()
		_ = w.Close()
		return "", nil, fmt.Errorf("sourceList: %w", err)
	}
	includedNames := make(map[string]bool, len(sources))
	for _, source := range sources {
		if includedNames[source.name] {
			continue
		}
		record, addErr := addReportFile(archive, source)
		if addErr != nil {
			// Retention can expire a dated log after the directory inventory.
			// Other source failures must still prevent an incomplete report.
			if source.isDailyLog && errors.Is(addErr, os.ErrNotExist) {
				continue
			}
			_ = archive.Close()
			_ = w.Close()
			return "", nil, fmt.Errorf("fileAdd: %w", addErr)
		}
		records = append(records, record)
		includedNames[record.Name] = true
	}
	nativeRecords, nativeFailures := a.addNativeCrashReports(archive, session)
	records = append(records, nativeRecords...)
	manifest.NativeCrashErrors = nativeFailures
	manifest.Files = records
	err = addReportManifest(archive, manifest)
	if err != nil {
		_ = archive.Close()
		_ = w.Close()
		return "", nil, fmt.Errorf("manifestAdd: %w", err)
	}
	err = archive.Close()
	if err != nil {
		_ = w.Close()
		return "", nil, fmt.Errorf("archiveClose: %w", err)
	}
	err = w.Close()
	if err != nil {
		return "", nil, fmt.Errorf("reportClose: %w", err)
	}
	err = os.Rename(temporaryPath, reportPath)
	if err != nil {
		return "", nil, fmt.Errorf("reportRename: %w", err)
	}
	isComplete = true
	return reportPath, records, nil
}

func (a *App) reportManifest(
	createdAt time.Time, title string,
	records []reportFileRecord,
) reportManifest {
	return a.sessionReportManifest(createdAt, title, records, nil)
}

func (a *App) sessionReportManifest(
	createdAt time.Time, title string, records []reportFileRecord,
	reportSession *launcherReportSession,
) reportManifest {
	var session launcherReportSession
	var sessionErr error
	if reportSession != nil {
		session = *reportSession
	} else {
		session, sessionErr = a.readReportSession()
	}
	clientError := ""
	if sessionErr != nil {
		clientError = sessionErr.Error()
	}
	a.mu.Lock()
	status := a.status
	gameServer := a.serviceSet.gameServer
	ctx := a.lifecycleCtx
	a.mu.Unlock()
	if reportSession != nil || session.client.IsModded || session.client.IsRemoteConnection {
		status.Identity = session.client.Profile
	}
	if session.server != nil || session.client.IsModded {
		gameServer = session.server
	}
	if session.client.IsRemoteConnection {
		gameServer = nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	gameplay := chat.BugContext{
		CapturedAt: createdAt, UserName: status.Identity,
	}
	gameplayError := ""
	retainedEvidenceError := ""
	if gameServer != nil {
		// Crash reports can outlive the client launch context.
		flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := gameServer.FlushDiagnosticEvidence(flushCtx)
		cancel()
		if err != nil {
			retainedEvidenceError = err.Error()
		}
		captured, err := gameServer.BugContext(ctx, status.Identity)
		if !captured.CapturedAt.IsZero() {
			gameplay = captured
		}
		if err != nil {
			gameplayError = err.Error()
		}
		if gameplay.CapturedAt.IsZero() {
			gameplay.CapturedAt = createdAt
		}
	}
	gameplay.IsModded = session.client.IsModded
	gameplay.ModNames = append([]string(nil), session.client.ModNames...)
	return reportManifest{
		ClientResults: a.clientSession.Results(),
		Client:        session.client, ClientError: clientError,
		Version: Version, CreatedAt: createdAt.Format(time.RFC3339), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		Title: title,
		State: reportState{
			Launcher: status.State, Message: status.Message,
			Identity: status.Identity,
			Auth:     status.Auth, Server: status.Server, Patch: status.Patch,
			Game: status.Game, Avatar: status.Avatar, AuthError: status.AuthError,
			ServerError: status.ServerError, PatchError: status.PatchError,
			GameError: status.GameError, AvatarError: status.AvatarError,
			LastRun: status.LastRun, IsLastRunFailure: status.IsLastRunFailure,
			IsCinematicSkipped: status.IsCinematicSkipped,
		},
		Gameplay: gameplay, GameplayError: gameplayError,
		Files: records, RetainedEvidenceError: retainedEvidenceError,
	}
}

func addReportText(archive *zip.Writer, title string, gameplay chat.BugContext) error {
	w, err := archive.Create("report.txt")
	if err != nil {
		return fmt.Errorf("textCreate: %w", err)
	}
	_, err = fmt.Fprintln(w, title)
	if err != nil {
		return fmt.Errorf("textWrite: %w", err)
	}
	_, err = fmt.Fprintf(w, "Command-spawned NPCs: %t\n", gameplay.IsNPCSpawnCommandUsed)
	if err != nil {
		return fmt.Errorf("spawnContextWrite: %w", err)
	}
	return nil
}

func reportSlug(title string) string {
	var slug strings.Builder
	isSeparator := false
	for _, character := range strings.ToLower(title) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			if slug.Len() >= maximumReportSlugSize {
				break
			}
			slug.WriteRune(character)
			isSeparator = false
			continue
		}
		if slug.Len() == 0 || isSeparator {
			continue
		}
		slug.WriteByte('-')
		isSeparator = true
	}
	result := strings.Trim(slug.String(), "-")
	if result == "" {
		return "report"
	}
	return result
}

func reportSources(logPath string, isEvidenceIncluded bool) ([]reportSource, error) {
	sources := make([]reportSource, 0, 8)
	err := filepath.WalkDir(logPath, func(
		path string, entry os.DirEntry, walkErr error,
	) error {
		if walkErr != nil {
			return fmt.Errorf("sourceWalk: %w", walkErr)
		}
		if entry.IsDir() && strings.EqualFold(entry.Name(), "snapshots") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		relativePath, relativeErr := filepath.Rel(logPath, path)
		if relativeErr != nil {
			return fmt.Errorf("sourceRelative: %w", relativeErr)
		}
		if !isEvidenceIncluded && filepath.Dir(relativePath) == "." && evidence.IsRetainedLog(entry.Name()) {
			return nil
		}
		isDailyLog := false
		if filepath.Dir(relativePath) == "." || filepath.Dir(relativePath) == "logs" {
			date, isRecognized := dailylog.FileDate(entry.Name())
			isDailyLog = isRecognized && !date.IsZero()
		}
		if extension != ".log" && extension != ".json" && extension != ".jsonl" && extension != ".txt" && !isDailyLog {
			return nil
		}
		sources = append(sources, reportSource{
			path:       path,
			name:       filepath.ToSlash(filepath.Join("logs", relativePath)),
			isDailyLog: isDailyLog,
		})
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return sources, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sourceList: %w", err)
	}
	return sources, nil
}

func addReportFile(archive *zip.Writer, source reportSource) (reportFileRecord, error) {
	r, err := os.Open(source.path)
	extension := filepath.Ext(source.path)
	if errors.Is(err, os.ErrNotExist) && source.isDailyLog && (extension == ".txt" || extension == ".log") {
		// Daily compression publishes the completed ZIP before removing its
		// raw source. Follow that completed archive if rollover won the race.
		source.path = strings.TrimSuffix(source.path, extension) + ".zip"
		source.name = strings.TrimSuffix(source.name, extension) + ".zip"
		r, err = os.Open(source.path)
	}
	if err != nil {
		return reportFileRecord{}, fmt.Errorf("sourceOpen: %w", err)
	}
	defer r.Close()
	fi, err := r.Stat()
	if err != nil {
		return reportFileRecord{}, fmt.Errorf("sourceStat: %w", err)
	}
	header := &zip.FileHeader{Name: source.name, Method: zip.Deflate}
	header.SetModTime(fi.ModTime())
	w, err := archive.CreateHeader(header)
	if err != nil {
		return reportFileRecord{}, fmt.Errorf("entryCreate: %w", err)
	}
	// Capture the observed file size even when another client or the server
	// keeps appending to a shared log during compression.
	_, err = io.CopyN(w, r, fi.Size())
	if err != nil {
		return reportFileRecord{}, fmt.Errorf("entryCopy: %w", err)
	}
	return reportFileRecord{
		Name: source.name, OriginalSize: fi.Size(), IncludedSize: fi.Size(),
		IsTruncated: false,
	}, nil
}

func addReportManifest(archive *zip.Writer, manifest reportManifest) error {
	contents, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("manifestMarshal: %w", err)
	}
	w, err := archive.Create("report.json")
	if err != nil {
		return fmt.Errorf("manifestCreate: %w", err)
	}
	_, err = w.Write(append(contents, '\n'))
	if err != nil {
		return fmt.Errorf("manifestWrite: %w", err)
	}
	return nil
}

func revealReportDirectory(path string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("explorer.exe", path)
	case "darwin":
		command = exec.Command("open", path)
	default:
		command = exec.Command("xdg-open", path)
	}
	err := command.Start()
	if err != nil {
		return fmt.Errorf("revealStart: %w", err)
	}
	return nil
}
