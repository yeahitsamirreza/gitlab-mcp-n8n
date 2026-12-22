package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	urlRegex        = regexp.MustCompile(`https?://[^\s<>"'\)]+`)
	gitlabPathRegex = regexp.MustCompile(`^/(.+?)/-/(jobs|pipelines)/(\d+)`)
)

type config struct {
	Port          string
	CORSOrigin    string
	MockMode      bool
	GitLabBaseURL string
	GitLabToken   string
	OpenAIAPIKey  string
	OpenAIBaseURL string
	OpenAIModel   string
	MaxLogLines   int
}

type chatRequest struct {
	Action    string `json:"action"`
	SessionID string `json:"sessionId"`
	ChatInput string `json:"chatInput"`
}

type chatResponse struct {
	Output string `json:"output"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type parsedGitLabURL struct {
	Scheme      string
	Host        string
	ProjectPath string
	Kind        string
	ID          string
}

type gitLabJob struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Stage         string `json:"stage"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason"`
	WebURL        string `json:"web_url"`
	Commit        struct {
		ID         string `json:"id"`
		ShortID    string `json:"short_id"`
		Title      string `json:"title"`
		AuthorName string `json:"author_name"`
	} `json:"commit"`
	Pipeline struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
		Ref    string `json:"ref"`
	} `json:"pipeline"`
	Runner struct {
		Description string `json:"description"`
	} `json:"runner"`
}

type gitLabDiff struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
	Diff    string `json:"diff"`
}

type openAIRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type openAIResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type sessionStore struct {
	mu       sync.RWMutex
	sessions map[string][]chatMessage
}

func newSessionStore() *sessionStore {
	return &sessionStore{sessions: make(map[string][]chatMessage)}
}

func (s *sessionStore) history(id string) []chatMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.sessions[id]
	out := make([]chatMessage, len(src))
	copy(out, src)
	return out
}

func (s *sessionStore) append(id string, userText, assistantText string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msgs := append(s.sessions[id],
		chatMessage{Role: "user", Content: userText},
		chatMessage{Role: "assistant", Content: assistantText},
	)
	// Keep the last 6 messages (3 turns) per session.
	if len(msgs) > 6 {
		msgs = msgs[len(msgs)-6:]
	}
	s.sessions[id] = msgs
}

type server struct {
	cfg        config
	store      *sessionStore
	httpClient *http.Client
}

func loadConfig() config {
	port := getEnv("PORT", "8080")
	mockStr := getEnv("MOCK_MODE", "true")
	mockMode := strings.EqualFold(mockStr, "true") || mockStr == "1"
	maxLines, err := strconv.Atoi(getEnv("MAX_LOG_LINES", "150"))
	if err != nil || maxLines <= 0 {
		maxLines = 150
	}
	return config{
		Port:          port,
		CORSOrigin:    getEnv("CORS_ORIGIN", "http://localhost:3000"),
		MockMode:      mockMode,
		GitLabBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("GITLAB_BASE_URL")), "/"),
		GitLabToken:   strings.TrimSpace(os.Getenv("GITLAB_TOKEN")),
		OpenAIAPIKey:  strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		OpenAIBaseURL: strings.TrimRight(getEnv("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/"),
		OpenAIModel:   getEnv("OPENAI_MODEL", "gpt-4o-mini"),
		MaxLogLines:   maxLines,
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	cfg := loadConfig()
	srv := &server{
		cfg:        cfg,
		store:      newSessionStore(),
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", srv.withCORS(srv.handleHealth))
	mux.HandleFunc("/api/chat", srv.withCORS(srv.handleChat))

	mode := "live"
	if cfg.MockMode {
		mode = "mock"
	}
	log.Printf("chatops-api listening on :%s (mode=%s, cors=%s)", cfg.Port, mode, cfg.CORSOrigin)
	log.Fatal(http.ListenAndServe(":"+cfg.Port, mux))
}

func (s *server) withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", s.cfg.CORSOrigin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	mode := "live"
	if s.cfg.MockMode {
		mode = "mock"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"mode":              mode,
		"gitlab_configured": s.cfg.GitLabBaseURL != "" && s.cfg.GitLabToken != "",
		"openai_configured": s.cfg.OpenAIAPIKey != "",
	})
}

func (s *server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	input := strings.TrimSpace(req.ChatInput)
	if input == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chatInput is required"})
		return
	}

	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = fmt.Sprintf("session-%d", time.Now().UnixNano())
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	hist := s.store.history(sessionID)

	var (
		reply string
		err   error
	)
	if s.cfg.MockMode {
		reply = s.handleMock(input, hist)
	} else {
		reply, err = s.handleLive(ctx, input, hist)
	}

	if err != nil {
		log.Printf("session=%s error=%v", sessionID, err)
		writeJSON(w, http.StatusBadGateway, chatResponse{
			Output: fmt.Sprintf("### Analysis Error\n\n%v", err),
		})
		return
	}

	s.store.append(sessionID, input, reply)
	writeJSON(w, http.StatusOK, chatResponse{Output: reply})
}

func (s *server) handleMock(input string, hist []chatMessage) string {
	parsed, ok := parseGitLabURL(input)
	if !ok {
		if len(hist) > 0 {
			return fmt.Sprintf(
				"> **Mock Mode** (no real GitLab or OpenAI call made)\n\n" +
					"Follow-up received for your active session: *\"%s\"*\n\n" +
					"In live mode (`MOCK_MODE=false`), I would answer using the previous job trace and commit diff stored in session memory. Paste another GitLab job URL to test a new diagnosis.",
				input,
			)
		}
		return "> **Mock Mode** (no real GitLab or OpenAI call made)\n\n" +
			"Please paste a GitLab job or pipeline URL to test the UI, for example:\n" +
			"- `https://gitlab.example.com/org/api/-/jobs/101` *(simulates **Developer-side**)*\n" +
			"- `https://gitlab.example.com/org/api/-/jobs/102` *(simulates **Operation-side**)*"
	}

	idNum, _ := strconv.Atoi(parsed.ID)
	lower := strings.ToLower(input)
	isOps := strings.Contains(lower, "oom") ||
		strings.Contains(lower, "runner") ||
		strings.Contains(lower, "secret") ||
		strings.Contains(lower, "timeout") ||
		idNum%2 == 0

	if isOps {
		return fmt.Sprintf(
			"> **Mock Mode** — simulated response for UI testing\n\n"+
				"### Diagnosis: Operation-side\n"+
				"- **Project:** `%s`\n"+
				"- **Target:** `%s/%s`\n"+
				"- **Root Cause:** Container terminated with exit code `137` (`OOMKilled`) on shared runner.\n"+
				"- **Who Fixes It:** DevOps / Infra team.\n"+
				"- **Suggested Fix:**\n"+
				"```text\nCheck runner memory limits in config.toml / Kubernetes pod spec and inspect node memory pressure.\n```",
			parsed.ProjectPath, parsed.Kind, parsed.ID,
		)
	}

	return fmt.Sprintf(
		"> **Mock Mode** — simulated response for UI testing\n\n"+
			"### Diagnosis: Developer-side\n"+
			"- **Project:** `%s`\n"+
			"- **Target:** `%s/%s`\n"+
			"- **Root Cause:** Unit test suite failed after the latest commit (`AssertionError` in test stage).\n"+
			"- **Who Fixes It:** Developer team.\n"+
			"- **Suggested Fix:**\n"+
			"```text\nReproduce the failing test locally, update the code or test expectation, and push a new commit.\n```",
		parsed.ProjectPath, parsed.Kind, parsed.ID,
	)
}

func (s *server) handleLive(ctx context.Context, input string, hist []chatMessage) (string, error) {
	if s.cfg.GitLabBaseURL == "" || s.cfg.GitLabToken == "" {
		return "", fmt.Errorf("live mode requires `GITLAB_BASE_URL` and `GITLAB_TOKEN` environment variables (or set `MOCK_MODE=true`)")
	}

	parsed, ok := parseGitLabURL(input)
	if !ok {
		if len(hist) > 0 && s.cfg.OpenAIAPIKey != "" {
			return s.callOpenAI(ctx, hist, input)
		}
		return "Please paste a GitLab job or pipeline URL (for example `https://gitlab.example.com/org/repo/-/jobs/123456`).", nil
	}

	allowed, err := url.Parse(s.cfg.GitLabBaseURL)
	if err != nil || allowed.Host == "" {
		return "", fmt.Errorf("invalid GITLAB_BASE_URL configuration")
	}
	if !strings.EqualFold(parsed.Host, allowed.Host) {
		return "", fmt.Errorf("URL host `%s` does not match configured `GITLAB_BASE_URL` host `%s`", parsed.Host, allowed.Host)
	}

	jobID := parsed.ID
	if parsed.Kind == "pipelines" {
		foundID, err := s.fetchFailedJobID(ctx, parsed.ProjectPath, parsed.ID)
		if err != nil {
			return "", err
		}
		jobID = foundID
	}

	job, err := s.fetchJob(ctx, parsed.ProjectPath, jobID)
	if err != nil {
		return "", err
	}

	trace, err := s.fetchJobTrace(ctx, parsed.ProjectPath, jobID)
	if err != nil {
		return "", err
	}
	traceTail := tailLines(trace, s.cfg.MaxLogLines, 12000)

	diffSummary := ""
	if job.Commit.ID != "" {
		if diff, derr := s.fetchCommitDiff(ctx, parsed.ProjectPath, job.Commit.ID); derr == nil {
			diffSummary = diff
		}
	}

	if s.cfg.OpenAIAPIKey != "" {
		prompt := buildAnalysisPrompt(parsed.ProjectPath, job, traceTail, diffSummary, input)
		return s.callOpenAI(ctx, hist, prompt)
	}

	return analyzeHeuristically(parsed.ProjectPath, job, traceTail), nil
}

func parseGitLabURL(text string) (*parsedGitLabURL, bool) {
	raw := urlRegex.FindString(text)
	if raw == "" {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, false
	}
	m := gitlabPathRegex.FindStringSubmatch(u.Path)
	if len(m) != 4 {
		return nil, false
	}
	return &parsedGitLabURL{
		Scheme:      u.Scheme,
		Host:        u.Host,
		ProjectPath: m[1],
		Kind:        m[2],
		ID:          m[3],
	}, true
}

func (s *server) gitlabGET(ctx context.Context, apiPath string) (*http.Response, error) {
	fullURL := s.cfg.GitLabBaseURL + apiPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", s.cfg.GitLabToken)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitLab request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("GitLab API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return resp, nil
}

func (s *server) fetchFailedJobID(ctx context.Context, projectPath, pipelineID string) (string, error) {
	escaped := url.PathEscape(projectPath)
	resp, err := s.gitlabGET(ctx, fmt.Sprintf("/api/v4/projects/%s/pipelines/%s/jobs?per_page=100", escaped, pipelineID))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var jobs []gitLabJob
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&jobs); err != nil {
		return "", err
	}
	if len(jobs) == 0 {
		return "", fmt.Errorf("no jobs found in pipeline `%s`", pipelineID)
	}
	for _, j := range jobs {
		if j.Status == "failed" {
			return strconv.Itoa(j.ID), nil
		}
	}
	return strconv.Itoa(jobs[0].ID), nil
}

func (s *server) fetchJob(ctx context.Context, projectPath, jobID string) (*gitLabJob, error) {
	escaped := url.PathEscape(projectPath)
	resp, err := s.gitlabGET(ctx, fmt.Sprintf("/api/v4/projects/%s/jobs/%s", escaped, jobID))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var job gitLabJob
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *server) fetchJobTrace(ctx context.Context, projectPath, jobID string) (string, error) {
	escaped := url.PathEscape(projectPath)
	resp, err := s.gitlabGET(ctx, fmt.Sprintf("/api/v4/projects/%s/jobs/%s/trace", escaped, jobID))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	// Keep only the trailing 64KB in memory even on huge logs.
	tail, err := readTail(resp.Body, 64*1024)
	if err != nil {
		return "", err
	}
	return string(tail), nil
}

func (s *server) fetchCommitDiff(ctx context.Context, projectPath, sha string) (string, error) {
	escaped := url.PathEscape(projectPath)
	resp, err := s.gitlabGET(ctx, fmt.Sprintf("/api/v4/projects/%s/repository/commits/%s/diff", escaped, url.PathEscape(sha)))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var diffs []gitLabDiff
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&diffs); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, d := range diffs {
		fmt.Fprintf(&b, "File: %s\n%s\n", d.NewPath, d.Diff)
		if b.Len() >= 4000 {
			break
		}
	}
	out := b.String()
	if len(out) > 4000 {
		out = out[:4000] + "\n... [diff truncated]"
	}
	return out, nil
}

func buildAnalysisPrompt(projectPath string, job *gitLabJob, traceTail, diffSummary, userInput string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "User message: %s\n", userInput)
	fmt.Fprintf(&b, "Project: %s\n", projectPath)
	fmt.Fprintf(&b, "Job: %s (ID %d, Stage: %s, Status: %s, FailureReason: %s)\n",
		job.Name, job.ID, job.Stage, job.Status, job.FailureReason)
	if job.Runner.Description != "" {
		fmt.Fprintf(&b, "Runner: %s\n", job.Runner.Description)
	}
	if job.Commit.ShortID != "" {
		fmt.Fprintf(&b, "Commit: %s - %s (by %s)\n", job.Commit.ShortID, job.Commit.Title, job.Commit.AuthorName)
	}
	fmt.Fprintf(&b, "\n--- Job Log Tail ---\n%s\n", traceTail)
	if diffSummary != "" {
		fmt.Fprintf(&b, "\n--- Commit Diff (truncated) ---\n%s\n", diffSummary)
	}
	return b.String()
}

func (s *server) callOpenAI(ctx context.Context, hist []chatMessage, prompt string) (string, error) {
	system := "You are a senior SRE/DevOps engineer diagnosing failed GitLab CI/CD jobs. " +
		"Keep answers concise, factual, and in clean Markdown. Always include: " +
		"1) Classification (**Developer-side** or **Operation-side**), " +
		"2) Root Cause (quote the exact failing line if present), " +
		"3) Concrete Fix Option."

	messages := make([]chatMessage, 0, len(hist)+2)
	messages = append(messages, chatMessage{Role: "system", Content: system})
	messages = append(messages, hist...)
	messages = append(messages, chatMessage{Role: "user", Content: prompt})

	payload, err := json.Marshal(openAIRequest{
		Model:    s.cfg.OpenAIModel,
		Messages: messages,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.OpenAIBaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.OpenAIAPIKey)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("LLM request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}

	var parsed openAIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("failed to parse LLM response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := string(bytes.TrimSpace(body))
		if parsed.Error != nil && parsed.Error.Message != "" {
			msg = parsed.Error.Message
		}
		return "", fmt.Errorf("LLM API returned HTTP %d: %s", resp.StatusCode, msg)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("LLM returned no choices")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func analyzeHeuristically(projectPath string, job *gitLabJob, traceTail string) string {
	combined := strings.ToLower(job.FailureReason + "\n" + traceTail)
	opsKeywords := []string{
		"oomkilled", "exit code 137", "no space left on device",
		"runner_system_failure", "job_execution_timeout", "stuck_or_timeout_failure",
		"could not resolve host", "connection timed out", "i/o timeout",
		"certificate has expired", "x509:", "docker daemon",
	}
	category := "Developer-side"
	hint := "Review the failing command/test output below and check your latest commit changes."
	for _, kw := range opsKeywords {
		if strings.Contains(combined, kw) {
			category = "Operation-side"
			hint = fmt.Sprintf("Matched infrastructure signal (`%s`). Check runner resources, disk space, TLS certs, or network connectivity.", kw)
			break
		}
	}

	snippet := tailLines(traceTail, 25, 2000)
	return fmt.Sprintf(
		"> **Heuristic Mode** (`OPENAI_API_KEY` not set — using real GitLab API data)\n\n"+
			"### Diagnosis: %s\n"+
			"- **Project:** `%s`\n"+
			"- **Job:** `%s` (ID `%d`, stage `%s`, status `%s`)\n"+
			"- **Failure Reason:** `%s`\n"+
			"- **Hint:** %s\n\n"+
			"```text\n%s\n```",
		category, projectPath, job.Name, job.ID, job.Stage, job.Status, job.FailureReason, hint, snippet,
	)
}

func readTail(r io.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	chunk := make([]byte, 32*1024)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if len(buf) > maxBytes*2 {
				buf = append([]byte(nil), buf[len(buf)-maxBytes:]...)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(buf) > maxBytes {
		return buf[len(buf)-maxBytes:], nil
	}
	return buf, nil
}

func tailLines(s string, maxLines, maxChars int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxChars {
		out = out[len(out)-maxChars:]
	}
	return strings.TrimSpace(out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
