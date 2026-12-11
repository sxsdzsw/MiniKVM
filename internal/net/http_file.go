package netchan

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"minikvm/internal/proto"
)

type registeredFile struct {
	Path      string
	Name      string
	Size      int64
	Token     string
	CreatedAt time.Time
}

// FileServer provides an isolated, rate-limited HTTP endpoint for lazy file transfers,
// and optionally hosts Master's local Web Console on the same port.
type FileServer struct {
	listenAddr     string
	publicHost     string
	rateLimitBytes int64
	extraMux       func(mux *http.ServeMux)

	mu    sync.RWMutex
	files map[string]registeredFile
}

// SetExtraRoutes registers additional HTTP routes (such as the local Web Console UI).
func (fs *FileServer) SetExtraRoutes(fn func(mux *http.ServeMux)) {
	fs.extraMux = fn
}

// NewFileServer creates a rate-limited HTTP file server (default 30 MB/s).
func NewFileServer(listenAddr, publicHost string, rateLimitMBps int) *FileServer {
	if rateLimitMBps <= 0 {
		rateLimitMBps = 30
	}
	return &FileServer{
		listenAddr:     listenAddr,
		publicHost:     publicHost,
		rateLimitBytes: int64(rateLimitMBps) * 1024 * 1024,
		files:          make(map[string]registeredFile),
	}
}

// RegisterFiles exposes local file paths under fresh random tokens and returns FileMeta entries.
func (fs *FileServer) RegisterFiles(paths []string) ([]proto.FileMeta, error) {
	metas := make([]proto.FileMeta, 0, len(paths))
	fs.mu.Lock()
	defer fs.mu.Unlock()

	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		token, err := randomToken(16)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(p)
		fs.files[token] = registeredFile{
			Path:      p,
			Name:      name,
			Size:      info.Size(),
			Token:     token,
			CreatedAt: time.Now(),
		}
		metas = append(metas, proto.FileMeta{
			Name:        name,
			Size:        info.Size(),
			DownloadURL: fmt.Sprintf("http://%s/files/%s", fs.publicHost, token),
			Token:       token,
		})
	}
	return metas, nil
}

// Serve runs the isolated HTTP server until ctx is canceled.
func (fs *FileServer) Serve(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/files/", fs.handleDownload)
	if fs.extraMux != nil {
		fs.extraMux(mux)
	}

	srv := &http.Server{
		Addr:              fs.listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (fs *FileServer) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/files/")
	if token == "" || r.Header.Get("X-MiniKVM-Token") != token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	fs.mu.RLock()
	entry, ok := fs.files[token]
	fs.mu.RUnlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	f, err := os.Open(entry.Path)
	if err != nil {
		http.Error(w, "file unavailable", http.StatusGone)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", entry.Name))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", entry.Size))

	limited := newRateLimitedReader(f, fs.rateLimitBytes)
	_, _ = io.Copy(w, limited)
}

// DownloadFile pulls a lazy-transferred file from the peer's HTTP service into destDir.
func DownloadFile(ctx context.Context, meta proto.FileMeta, destDir string) (string, error) {
	if destDir == "" {
		destDir = filepath.Join(os.TempDir(), "minikvm-files")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.DownloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-MiniKVM-Token", meta.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s failed: status %d", meta.Name, resp.StatusCode)
	}

	safeName := filepath.Base(meta.Name)
	outPath := filepath.Join(destDir, safeName)
	out, err := os.Create(outPath)
	if err != nil {
		return "", err
	}
	defer out.Close()

	if _, err := io.Copy(out, resp.Body); err != nil {
		return "", err
	}
	return outPath, nil
}

type rateLimitedReader struct {
	r           io.Reader
	bytesPerSec int64
	startedAt   time.Time
	totalRead   int64
}

func newRateLimitedReader(r io.Reader, bytesPerSec int64) *rateLimitedReader {
	return &rateLimitedReader{
		r:           r,
		bytesPerSec: bytesPerSec,
		startedAt:   time.Now(),
	}
}

func (l *rateLimitedReader) Read(p []byte) (int, error) {
	if len(p) > 64*1024 {
		p = p[:64*1024]
	}
	n, err := l.r.Read(p)
	if n > 0 && l.bytesPerSec > 0 {
		l.totalRead += int64(n)
		expected := time.Duration(float64(l.totalRead) / float64(l.bytesPerSec) * float64(time.Second))
		if actual := time.Since(l.startedAt); expected > actual {
			time.Sleep(expected - actual)
		}
	}
	return n, err
}

func randomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
