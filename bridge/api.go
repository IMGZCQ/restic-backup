package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

const maxJSONBody = 1 << 20

type appHandler struct {
	publicDir string
	basePath  string
	service   *service
}

func newHandler(publicDir, basePath string, service *service) (http.Handler, error) {
	indexPath := filepath.Join(publicDir, "index.html")
	if info, err := os.Stat(indexPath); err != nil || info.IsDir() {
		return nil, fmt.Errorf("public/index.html is unavailable")
	}
	return &appHandler{
		publicDir: publicDir,
		basePath:  cleanBasePath(basePath),
		service:   service,
	}, nil
}

func (h *appHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if r.URL.Path == "/healthz" || (h.basePath != "" && r.URL.Path == h.basePath+"/healthz") {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"version": h.service.version,
		})
		return
	}

	requestPath := r.URL.Path
	if h.basePath != "" {
		switch {
		case requestPath == h.basePath:
			target := h.basePath + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
			return
		case strings.HasPrefix(requestPath, h.basePath+"/"):
			requestPath = strings.TrimPrefix(requestPath, h.basePath)
		case strings.HasPrefix(requestPath, "/api/"):
			// Local development and health probes may access API routes without
			// the proxy prefix. Installed MDesk traffic always includes it.
		default:
			http.NotFound(w, r)
			return
		}
	}
	if requestPath == "" {
		requestPath = "/"
	}
	if strings.HasPrefix(requestPath, "/api/") {
		h.handleAPI(w, r, requestPath)
		return
	}
	h.serveStatic(w, r, requestPath)
}

func (h *appHandler) handleAPI(w http.ResponseWriter, r *http.Request, requestPath string) {
	segments := splitAPIPath(requestPath)
	if len(segments) == 0 {
		http.NotFound(w, r)
		return
	}

	switch segments[0] {
	case "health":
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	case "filesystem":
		h.handleFilesystem(w, r, segments)
	case "system":
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, h.service.systemView())
	case "settings":
		h.handleSettings(w, r, segments)
	case "repositories":
		h.handleRepositories(w, r, segments)
	case "jobs":
		h.handleJobs(w, r, segments)
	default:
		writeError(w, http.StatusNotFound, "API endpoint not found")
	}
}

func (h *appHandler) handleRepositories(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) >= 2 && segments[1] == "health" {
		switch {
		case len(segments) == 2 && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{
				"repositories": h.service.repositoryHealthList(r.Context(), false, false),
			})
		case len(segments) == 3 && segments[2] == "check" && r.Method == http.MethodPost:
			writeJSON(w, http.StatusOK, map[string]any{
				"repositories": h.service.repositoryHealthList(r.Context(), true, true),
			})
		case len(segments) == 2:
			methodNotAllowed(w, "GET")
		default:
			writeError(w, http.StatusNotFound, "API endpoint not found")
		}
		return
	}

	if len(segments) == 1 {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{
				"repositories": h.service.store.publicRepositories(),
			})
		case http.MethodPost:
			var request createRepositoryRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			response, err := h.service.createRepository(request)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, response)
		default:
			methodNotAllowed(w, "GET, POST")
		}
		return
	}

	repositoryID := segments[1]
	if len(segments) == 2 {
		switch r.Method {
		case http.MethodGet:
			view, err := h.service.store.publicRepository(repositoryID)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		case http.MethodPut:
			var request updateRepositoryRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			view, err := h.service.updateRepository(repositoryID, request)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		case http.MethodDelete:
			if err := h.service.deleteRepository(repositoryID); err != nil {
				writeAPIError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			methodNotAllowed(w, "GET, PUT, DELETE")
		}
		return
	}

	if len(segments) == 4 {
		switch segments[2] {
		case "tasks":
			switch r.Method {
			case http.MethodPut:
				var request taskRequest
				if err := readJSON(w, r, &request); err != nil {
					return
				}
				task, err := h.service.updateTask(repositoryID, segments[3], request)
				if err != nil {
					writeAPIError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, task)
			case http.MethodDelete:
				if err := h.service.deleteTask(repositoryID, segments[3]); err != nil {
					writeAPIError(w, err)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				methodNotAllowed(w, "PUT, DELETE")
			}
		case "snapshots":
			switch r.Method {
			case http.MethodGet:
				snapshot, err := h.service.snapshotDetail(r.Context(), repositoryID, segments[3])
				if err != nil {
					writeAPIError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, snapshot)
			case http.MethodDelete:
				job, err := h.service.deleteSnapshot(repositoryID, segments[3])
				if err != nil {
					writeAPIError(w, err)
					return
				}
				writeJSON(w, http.StatusAccepted, job)
			default:
				methodNotAllowed(w, "GET, DELETE")
			}
		default:
			writeError(w, http.StatusNotFound, "API endpoint not found")
		}
		return
	}

	if len(segments) == 5 {
		switch {
		case segments[2] == "tasks" && segments[4] == "run":
			if !requireMethod(w, r, http.MethodPost) {
				return
			}
			job, err := h.service.runTask(repositoryID, segments[3])
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, job)
		case segments[2] == "snapshots" && segments[4] == "entries":
			if !requireMethod(w, r, http.MethodGet) {
				return
			}
			offset, err := queryInt(r, "offset", 0)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			limit, err := queryInt(r, "limit", 500)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			entries, err := h.service.snapshotEntries(
				r.Context(),
				repositoryID,
				segments[3],
				r.URL.Query().Get("path"),
				offset,
				limit,
			)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, entries)
		case segments[2] == "snapshots" && segments[4] == "search":
			if !requireMethod(w, r, http.MethodGet) {
				return
			}
			limit, err := queryInt(r, "limit", 200)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			result, err := h.service.snapshotSearch(
				r.Context(),
				repositoryID,
				segments[3],
				r.URL.Query().Get("q"),
				limit,
			)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		case segments[2] == "snapshots" && segments[4] == "download":
			if !requireMethod(w, r, http.MethodGet) {
				return
			}
			requestedPath := r.URL.Query().Get("path")
			filename := path.Base(requestedPath)
			if filename == "" || filename == "." || filename == "/" {
				filename = "download"
			}
			stream := &downloadResponseWriter{
				ResponseWriter: w,
				onFirstWrite: func() {
					setDownloadHeaders(w, filename)
					w.WriteHeader(http.StatusOK)
				},
			}
			if err := h.service.snapshotDownload(
				r.Context(),
				repositoryID,
				segments[3],
				requestedPath,
				stream,
			); err != nil {
				if !stream.started {
					writeAPIError(w, err)
					return
				}
				panic(http.ErrAbortHandler)
			}
			if !stream.started {
				setDownloadHeaders(w, filename)
				w.WriteHeader(http.StatusOK)
			}
		default:
			writeError(w, http.StatusNotFound, "API endpoint not found")
		}
		return
	}

	if len(segments) != 3 {
		writeError(w, http.StatusNotFound, "API endpoint not found")
		return
	}

	switch segments[2] {
	case "test":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		result, err := h.service.testRepository(repositoryID)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case "init":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		job, err := h.service.initializeRepository(repositoryID)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	case "backup":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request backupRequest
		if err := readJSON(w, r, &request); err != nil {
			return
		}
		job, err := h.service.queueBackup(repositoryID, request)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	case "snapshots":
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		snapshots, err := h.service.snapshots(r.Context(), repositoryID)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"snapshots": snapshots})
	case "tasks":
		switch r.Method {
		case http.MethodGet:
			tasks, err := h.service.listTasks(repositoryID)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
		case http.MethodPost:
			var request taskRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			task, err := h.service.createTask(repositoryID, request)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, task)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "stats":
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		stats, err := h.service.stats(repositoryID)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, stats)
	case "restore":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request restoreRequest
		if err := readJSON(w, r, &request); err != nil {
			return
		}
		job, err := h.service.queueRestore(repositoryID, request)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	case "check":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request checkRequest
		if err := readJSON(w, r, &request); err != nil {
			return
		}
		job, err := h.service.queueCheck(repositoryID, request)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	case "forget":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request forgetRequest
		if err := readJSON(w, r, &request); err != nil {
			return
		}
		job, err := h.service.queueForget(repositoryID, request)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	case "prune":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		job, err := h.service.queuePrune(repositoryID)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	default:
		writeError(w, http.StatusNotFound, "API endpoint not found")
	}
}

func (h *appHandler) handleSettings(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 1 {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, h.service.store.settings())
		case http.MethodPut:
			var request settingsRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			if err := h.service.store.updateSettings(
				request.DefaultHost,
				request.OverdueThresholdHours,
				request.NotificationPreferences,
			); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, h.service.store.settings())
		default:
			methodNotAllowed(w, "GET, PUT")
		}
		return
	}

	if len(segments) >= 2 && segments[1] == "channels" {
		h.handleNotificationChannels(w, r, segments)
		return
	}

	// 旧版单一 Webhook 接口，按「自定义」渠道处理，保留一个版本以兼容既有调用方。
	if len(segments) == 2 && segments[1] == "webhook" {
		switch r.Method {
		case http.MethodPut:
			var request channelRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			if err := h.service.setWebhookURL(request.URL); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, h.service.store.settings())
		case http.MethodDelete:
			if err := h.service.store.clearWebhookURL(); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, h.service.store.settings())
		default:
			methodNotAllowed(w, "PUT, DELETE")
		}
		return
	}

	if len(segments) == 3 && segments[1] == "webhook" && segments[2] == "test" {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		if err := h.service.testWebhook(r.Context()); err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}

	writeError(w, http.StatusNotFound, "API endpoint not found")
}

// handleNotificationChannels 处理 api/settings/channels 下的渠道配置与测试。
func (h *appHandler) handleNotificationChannels(
	w http.ResponseWriter,
	r *http.Request,
	segments []string,
) {
	if len(segments) == 3 {
		channelType := segments[2]
		switch r.Method {
		case http.MethodPut:
			var request channelRequest
			if err := readJSON(w, r, &request); err != nil {
				return
			}
			if err := h.service.store.setNotificationChannel(channelType, request.URL, request.Secret); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, h.service.store.settings())
		case http.MethodDelete:
			if err := h.service.store.clearNotificationChannel(channelType); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, h.service.store.settings())
		default:
			methodNotAllowed(w, "PUT, DELETE")
		}
		return
	}

	if len(segments) == 4 && segments[3] == "test" {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request channelRequest
		if err := readJSON(w, r, &request); err != nil {
			return
		}
		result, err := h.service.testNotificationChannel(
			r.Context(),
			segments[2],
			notificationChannelCredential{URL: request.URL, Secret: request.Secret},
		)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		// 业务失败也返回 200，让设置页能展示厂商返回的真实原因。
		writeJSON(w, http.StatusOK, result)
		return
	}

	writeError(w, http.StatusNotFound, "API endpoint not found")
}

func (h *appHandler) handleJobs(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 1 {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"jobs": h.service.jobs.list()})
		case http.MethodDelete:
			deleted, err := h.service.jobs.clear()
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
		default:
			methodNotAllowed(w, "GET, DELETE")
		}
		return
	}
	if len(segments) == 2 {
		switch r.Method {
		case http.MethodGet:
			job, err := h.service.jobs.get(segments[1])
			if err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, job)
		case http.MethodDelete:
			if err := h.service.jobs.delete(segments[1]); err != nil {
				writeAPIError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": segments[1]})
		default:
			methodNotAllowed(w, "GET, DELETE")
		}
		return
	}
	if len(segments) == 3 && segments[2] == "cancel" {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		job, err := h.service.jobs.cancel(segments[1])
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
		return
	}
	writeError(w, http.StatusNotFound, "API endpoint not found")
}

func (h *appHandler) serveStatic(w http.ResponseWriter, r *http.Request, requestPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	cleaned := path.Clean("/" + requestPath)
	relative := strings.TrimPrefix(cleaned, "/")
	if relative == "" || relative == "." {
		relative = "index.html"
	}
	fullPath := filepath.Join(h.publicDir, filepath.FromSlash(relative))
	if !pathWithin(h.publicDir, fullPath) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(fullPath)
	if err == nil && info.IsDir() {
		fullPath = filepath.Join(fullPath, "index.html")
		info, err = os.Stat(fullPath)
	}
	if err != nil || info.IsDir() {
		if strings.Contains(path.Base(relative), ".") {
			http.NotFound(w, r)
			return
		}
		fullPath = filepath.Join(h.publicDir, "index.html")
		info, err = os.Stat(fullPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	if strings.HasPrefix(cleaned, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	file, err := os.Open(fullPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	http.ServeContent(w, r, filepath.Base(fullPath), info.ModTime(), file)
}

func splitAPIPath(requestPath string) []string {
	raw := strings.Split(strings.TrimPrefix(requestPath, "/api/"), "/")
	result := make([]string, 0, len(raw))
	for _, segment := range raw {
		if segment != "" {
			result = append(result, segment)
		}
	}
	return result
}

func queryInt(r *http.Request, key string, fallback int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return value, nil
}

type downloadResponseWriter struct {
	http.ResponseWriter
	onFirstWrite func()
	started      bool
}

func (w *downloadResponseWriter) Write(data []byte) (int, error) {
	if !w.started {
		w.started = true
		w.onFirstWrite()
	}
	return w.ResponseWriter.Write(data)
}

func setDownloadHeaders(w http.ResponseWriter, filename string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(
		"Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": filename}),
	)
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		err = errors.New("request body must contain exactly one JSON value")
		writeError(w, http.StatusBadRequest, err.Error())
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func writeAPIError(w http.ResponseWriter, err error) {
	message := safeJobText(err.Error())
	status := http.StatusBadRequest
	switch {
	case strings.Contains(message, "not found"):
		status = http.StatusNotFound
	case strings.Contains(message, "already has a running job"),
		strings.Contains(message, "already running"),
		strings.Contains(message, "already exists"),
		strings.Contains(message, "is running and cannot"),
		strings.Contains(message, "cannot be deleted"):
		status = http.StatusConflict
	case strings.HasPrefix(message, "restic "),
		strings.HasPrefix(message, "SSH "),
		strings.HasPrefix(message, "run restic:"),
		strings.HasPrefix(message, "start restic:"),
		strings.HasPrefix(message, "open restic"):
		status = http.StatusBadGateway
	}
	writeError(w, status, message)
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	methodNotAllowed(w, method)
	return false
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "HTTP method not allowed")
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
			"script-src 'self'; connect-src 'self'; font-src 'self'; object-src 'none'; "+
			"base-uri 'self'; form-action 'self'; frame-ancestors 'self'")
}

func pathWithin(root, target string) bool {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(rootAbs, targetAbs)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
