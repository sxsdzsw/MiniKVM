package netchan

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"minikvm/internal/proto"
)

const (
	maxRegisteredFiles = 512
	registeredFileTTL  = 2 * time.Hour
	maxDirWalkEntries  = 20000
)

type registeredFile struct {
	Path      string
	Name      string
	Size      int64
	Token     string
	IsDir     bool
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

// RegisterFiles exposes local file or directory paths under fresh random tokens and returns FileMeta entries.
func (fs *FileServer) RegisterFiles(paths []string) ([]proto.FileMeta, error) {
	metas := make([]proto.FileMeta, 0, len(paths))
	fs.mu.Lock()
	defer fs.mu.Unlock()

	fs.pruneExpiredLocked(time.Now())

	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		size := info.Size()
		if isDir {
			dirSize, derr := calcDirSize(p)
			if derr != nil {
				continue
			}
			size = dirSize
		}
		token, err := randomToken(16)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(p)
		fs.files[token] = registeredFile{
			Path:      p,
			Name:      name,
			Size:      size,
			Token:     token,
			IsDir:     isDir,
			CreatedAt: time.Now(),
		}
		metas = append(metas, proto.FileMeta{
			Name:        name,
			Size:        size,
			DownloadURL: fmt.Sprintf("http://%s/files/%s", fs.publicHost, token),
			Token:       token,
			IsDir:       isDir,
		})
	}
	return metas, nil
}

func (fs *FileServer) pruneExpiredLocked(now time.Time) {
	for tok, entry := range fs.files {
		if now.Sub(entry.CreatedAt) > registeredFileTTL {
			delete(fs.files, tok)
		}
	}
	if len(fs.files) > maxRegisteredFiles {
		// 仅保留最新一批，避免长期运行时注册表无限增长。
		for tok, entry := range fs.files {
			if now.Sub(entry.CreatedAt) > 10*time.Minute {
				delete(fs.files, tok)
			}
		}
	}
}

func calcDirSize(root string) (int64, error) {
	var total int64
	entries := 0
	err := filepath.WalkDir(root, func(_ string, d iofs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		entries++
		if entries > maxDirWalkEntries {
			return errors.New("directory exceeds entry limit")
		}
		if !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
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

	if entry.IsDir {
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", entry.Name+".tar"))
		fs.streamDirectoryTar(r.Context(), w, entry.Path)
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

func (fs *FileServer) streamDirectoryTar(ctx context.Context, w http.ResponseWriter, root string) {
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		entries := 0
		walkErr := filepath.WalkDir(root, func(path string, d iofs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil || rel == "." {
				return nil
			}
			entries++
			if entries > maxDirWalkEntries {
				return errors.New("directory exceeds entry limit")
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return nil
			}
			hdr.Name = filepath.ToSlash(rel)
			if d.IsDir() {
				hdr.Name += "/"
				return tw.WriteHeader(hdr)
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			_, copyErr := io.Copy(tw, f)
			_ = f.Close()
			return copyErr
		})
		closeErr := tw.Close()
		if walkErr != nil {
			_ = pw.CloseWithError(walkErr)
			return
		}
		_ = pw.CloseWithError(closeErr)
	}()

	limited := newRateLimitedReader(pr, fs.rateLimitBytes)
	_, _ = io.Copy(w, limited)
	_ = pr.Close()
}

// lanHTTPClient 专用于局域网点对点直连，显式禁用 Proxy（避免受 HTTP_PROXY/Clash 等代理劫持导致 502）。
var lanHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
}

// DownloadFile pulls a lazy-transferred file or tar-streamed directory from the peer's HTTP service into destDir.
func DownloadFile(ctx context.Context, meta proto.FileMeta, destDir string) (string, error) {
	return DownloadFileWithProgress(ctx, meta, destDir, nil)
}

type progressReader struct {
	r          io.Reader
	pending    int64
	lastReport time.Time
	onDelta    func(int64)
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.pending += int64(n)
		now := time.Now()
		if pr.pending >= 128*1024 || now.Sub(pr.lastReport) >= 80*time.Millisecond {
			pr.onDelta(pr.pending)
			pr.pending = 0
			pr.lastReport = now
		}
	}
	if err != nil && pr.pending > 0 {
		pr.onDelta(pr.pending)
		pr.pending = 0
	}
	return n, err
}

// DownloadFileWithProgress pulls a file or tar-streamed directory while reporting incremental byte progress.
func DownloadFileWithProgress(ctx context.Context, meta proto.FileMeta, destDir string, onProgress func(deltaBytes int64)) (string, error) {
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

	resp, err := lanHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s (%s) failed: status %d", meta.Name, meta.DownloadURL, resp.StatusCode)
	}

	var body io.Reader = resp.Body
	if onProgress != nil {
		body = &progressReader{r: resp.Body, lastReport: time.Now(), onDelta: onProgress}
	}

	safeName := sanitizeFileName(meta.Name)
	if meta.IsDir {
		targetDir := filepath.Join(destDir, safeName)
		if err := extractTarToDir(ctx, body, targetDir); err != nil {
			_ = os.RemoveAll(targetDir)
			return "", err
		}
		return targetDir, nil
	}

	outPath := filepath.Join(destDir, safeName)
	out, err := os.Create(outPath)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, body)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(outPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(outPath)
		return "", closeErr
	}
	return outPath, nil
}

func sanitizeFileName(name string) string {
	// 兼容 Windows 反斜杠与 Unix 斜杠，防止路径穿越。
	cleaned := strings.ReplaceAll(name, "\\", "/")
	base := filepath.Base(cleaned)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "minikvm-item"
	}
	return base
}

func extractTarToDir(ctx context.Context, r io.Reader, targetDir string) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	cleanRoot := filepath.Clean(targetDir)
	tr := tar.NewReader(r)
	entries := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		entries++
		if entries > maxDirWalkEntries {
			return errors.New("tar archive exceeds entry limit")
		}
		rel := filepath.Clean(filepath.FromSlash(hdr.Name))
		if rel == "." || rel == "" {
			continue
		}
		if filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." {
			return fmt.Errorf("unsafe tar path: %q", hdr.Name)
		}
		dst := filepath.Join(cleanRoot, rel)
		if dst != cleanRoot && !strings.HasPrefix(dst, cleanRoot+string(os.PathSeparator)) {
			return fmt.Errorf("tar path escapes root: %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			perm := os.FileMode(hdr.Mode) & 0o777
			if perm == 0 {
				perm = 0o644
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
}

// CleanupOldDragDirs removes temporary drag-* directories older than maxAge.
func CleanupOldDragDirs(baseDir string, maxAge time.Duration) {
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), "minikvm-files")
	}
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "drag-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(baseDir, e.Name()))
		}
	}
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
