package main

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type API struct {
	storage *Storage
}

func NewAPI(storage *Storage) *API {
	return &API{storage: storage}
}

func (a *API) handleTracks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		q = strings.TrimSpace(r.URL.Query().Get("search"))
	}

	var tracks []Track
	if q != "" {
		tracks = a.storage.SearchTracks(q)
	} else {
		tracks = a.storage.GetTracks()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(tracks)
}

func (a *API) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1024 MB max memory for multi-part parse
	if err := r.ParseMultipartForm(1024 << 20); err != nil {
		http.Error(w, "Failed to parse form: "+err.Error(), http.StatusBadRequest)
		return
	}

	formFiles := r.MultipartForm.File["files"]
	if len(formFiles) == 0 {
		// fallback to "file"
		formFiles = r.MultipartForm.File["file"]
	}

	if len(formFiles) == 0 {
		http.Error(w, "No files uploaded", http.StatusBadRequest)
		return
	}

	uploadedTracks := make([]Track, 0, len(formFiles))

	for _, fileHeader := range formFiles {
		src, err := fileHeader.Open()
		if err != nil {
			continue
		}

		id := generateID()
		ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
		if ext == "" {
			ext = ".mp3"
		}
		filename := id + ext
		destPath := a.storage.GetAudioPath(filename)

		dst, err := os.Create(destPath)
		if err != nil {
			src.Close()
			continue
		}

		_, err = io.Copy(dst, src)
		src.Close()
		dst.Close()

		if err != nil {
			_ = os.Remove(destPath)
			continue
		}

		// Extract metadata & cover
		track, coverBytes, coverExt := ExtractMetadata(destPath, fileHeader.Filename)
		track.ID = id
		track.Filename = filename
		track.CoverExt = coverExt
		track.CreatedAt = time.Now()

		if err := a.storage.AddTrack(track, coverBytes); err == nil {
			uploadedTracks = append(uploadedTracks, track)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"uploaded": uploadedTracks,
		"count":    len(uploadedTracks),
	})
}

func (a *API) handleStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/stream/")
	track, ok := a.storage.GetTrack(id)
	if !ok {
		http.NotFound(w, r)
		return
	}

	audioPath := a.storage.GetAudioPath(track.Filename)
	f, err := os.Open(audioPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ext := filepath.Ext(track.Filename)
	contentType := SniffContentType(ext)

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	// Allow partial range caching so seeking and chunk streaming are instant without re-downloading entire file
	w.Header().Set("Cache-Control", "private, max-age=3600")

	http.ServeContent(w, r, track.OriginalName, fi.ModTime(), f)
}

func (a *API) handleCover(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/cover/")
	track, ok := a.storage.GetTrack(id)

	var f *os.File
	var ext string

	if ok && track.HasCover && track.CoverExt != "" {
		coverPath := a.storage.GetCoverPath(track.ID, track.CoverExt)
		if file, err := os.Open(coverPath); err == nil {
			f = file
			ext = strings.ToLower(track.CoverExt)
		}
	}

	// Robust fallback: search covers directory for any matching extension
	if f == nil {
		for _, e := range []string{"jpg", "jpeg", "png", "webp"} {
			cp := filepath.Join(a.storage.coversDir, fmt.Sprintf("%s.%s", id, e))
			if file, err := os.Open(cp); err == nil {
				f = file
				ext = e
				break
			}
		}
	}

	if f == nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	isThumb := r.URL.Query().Get("size") == "thumb" || r.URL.Query().Get("thumb") == "1"
	if isThumb {
		thumbPath := filepath.Join(a.storage.coversDir, id+"_thumb128.jpg")
		thumbFi, thumbErr := os.Stat(thumbPath)
		if thumbErr != nil || thumbFi.ModTime().Before(fi.ModTime()) {
			if err := generateCoverThumb128(f, thumbPath); err == nil {
				thumbFi, thumbErr = os.Stat(thumbPath)
			} else {
				_, _ = f.Seek(0, io.SeekStart)
			}
		}
		if thumbErr == nil {
			etag := fmt.Sprintf(`"%s-thumb-%d-%d"`, id, thumbFi.ModTime().UnixNano(), thumbFi.Size())
			if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			tf, openErr := os.Open(thumbPath)
			if openErr == nil {
				defer tf.Close()
				w.Header().Set("Content-Type", "image/jpeg")
				w.Header().Set("ETag", etag)
				w.Header().Set("Cache-Control", "public, max-age=86400")
				http.ServeContent(w, r, "cover_thumb.jpg", thumbFi.ModTime(), tf)
				return
			}
		}
	}

	etag := fmt.Sprintf(`"%s-%d-%d"`, id, fi.ModTime().UnixNano(), fi.Size())
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	mime := "image/jpeg"
	if ext == "png" {
		mime = "image/png"
	} else if ext == "webp" {
		mime = "image/webp"
	}

	w.Header().Set("Content-Type", mime)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	http.ServeContent(w, r, "cover."+ext, fi.ModTime(), f)
}

func generateCoverThumb128(src io.Reader, destPath string) error {
	img, _, err := image.Decode(src)
	if err != nil {
		return err
	}

	const targetSize = 128
	b := img.Bounds()
	srcW := b.Dx()
	srcH := b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return fmt.Errorf("invalid image dimensions")
	}

	// Center-crop to square, then scale to 128x128
	cropSize := srcW
	if srcH < cropSize {
		cropSize = srcH
	}
	offsetX := b.Min.X + (srcW-cropSize)/2
	offsetY := b.Min.Y + (srcH-cropSize)/2

	dst := image.NewRGBA(image.Rect(0, 0, targetSize, targetSize))
	for y := 0; y < targetSize; y++ {
		sy := offsetY + (y*cropSize)/targetSize
		for x := 0; x < targetSize; x++ {
			sx := offsetX + (x*cropSize)/targetSize
			dst.Set(x, y, img.At(sx, sy))
		}
	}

	tmpPath := destPath + ".tmp"
	out, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(out, dst, &jpeg.Options{Quality: 85}); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, destPath)
}

func (a *API) handleDeleteTrack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/tracks/")
	if err := a.storage.DeleteTrack(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
}

func (a *API) handleState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st := a.storage.GetState()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)

	case http.MethodPost:
		var st PlaybackState
		if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
			http.Error(w, "Invalid body", http.StatusBadRequest)
			return
		}
		if err := a.storage.SaveState(st); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *API) handleUpdateDuration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/duration/")
	durStr := r.URL.Query().Get("seconds")
	sec, err := strconv.ParseFloat(durStr, 64)
	if err != nil || sec <= 0 {
		http.Error(w, "Invalid seconds", http.StatusBadRequest)
		return
	}

	a.storage.UpdateTrackDuration(id, sec)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
}

func (a *API) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	stats := a.storage.GetStats()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stats)
}

func (a *API) handleOpenStorage(w http.ResponseWriter, r *http.Request) {
	audioDir := a.storage.GetStats().StorageDir
	cmd := exec.Command("explorer.exe", audioDir)
	_ = cmd.Start()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
}
