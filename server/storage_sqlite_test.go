package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteMigrationAndFTS5(t *testing.T) {
	tmpDir := t.TempDir()

	initialTracks := []Track{
		{
			ID:           "t-1",
			Title:        "Bohemian Rhapsody",
			Artist:       "Queen",
			Album:        "A Night at the Opera",
			Genre:        "Rock",
			Duration:     354,
			Format:       "FLAC",
			IsLossless:   true,
			Filename:     "t-1.flac",
			OriginalName: "bohemian.flac",
			CreatedAt:    time.Now(),
		},
		{
			ID:           "t-2",
			Title:        "Midnight City",
			Artist:       "M83",
			Album:        "Hurry Up, We're Dreaming",
			Genre:        "Synthwave",
			Duration:     243,
			Format:       "MP3",
			Filename:     "t-2.mp3",
			OriginalName: "midnight.mp3",
			CreatedAt:    time.Now(),
		},
	}

	libPath := filepath.Join(tmpDir, "library.json")
	data, err := json.Marshal(initialTracks)
	if err != nil {
		t.Fatalf("marshal initial tracks: %v", err)
	}
	if err := os.WriteFile(libPath, data, 0644); err != nil {
		t.Fatalf("write library.json: %v", err)
	}

	st, err := NewStorage(tmpDir)
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	defer st.Close()

	if _, err := os.Stat(libPath + ".bak"); err != nil {
		t.Fatalf("expected library.json.bak to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "library.db")); err != nil {
		t.Fatalf("expected library.db to exist: %v", err)
	}

	tracks := st.GetTracks()
	if len(tracks) != 2 {
		t.Fatalf("expected 2 migrated tracks, got %d", len(tracks))
	}

	// FTS5 search
	found := st.SearchTracks("Queen")
	if len(found) != 1 || found[0].ID != "t-1" {
		t.Fatalf("expected FTS5 search for 'Queen' to return t-1, got %+v", found)
	}

	foundPrefix := st.SearchTracks("Midn")
	if len(foundPrefix) != 1 || foundPrefix[0].ID != "t-2" {
		t.Fatalf("expected FTS5 prefix search for 'Midn' to return t-2, got %+v", foundPrefix)
	}

	// AddTrack + UpdateTrackMetadata + DeleteTrack
	newTrack := Track{
		ID:        "t-3",
		Title:     "Starlight",
		Artist:    "Muse",
		Album:     "Black Holes",
		Format:    "MP3",
		Filename:  "t-3.mp3",
		CreatedAt: time.Now(),
	}
	if err := st.AddTrack(newTrack, nil); err != nil {
		t.Fatalf("AddTrack: %v", err)
	}
	if err := st.UpdateTrackMetadata("t-3", "Starlight (Remastered)", "", "", 2006, "Alt Rock"); err != nil {
		t.Fatalf("UpdateTrackMetadata: %v", err)
	}
	foundMuse := st.SearchTracks("Remastered")
	if len(foundMuse) != 1 || foundMuse[0].ID != "t-3" {
		t.Fatalf("expected FTS5 search after update to find t-3, got %+v", foundMuse)
	}

	if err := st.DeleteTrack("t-3"); err != nil {
		t.Fatalf("DeleteTrack: %v", err)
	}
	if len(st.SearchTracks("Muse")) != 0 {
		t.Fatalf("expected deleted track to be removed from FTS5 index")
	}
}

func TestCoverThumb128AndETag(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := NewStorage(tmpDir)
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	defer st.Close()

	// Create a 300x200 JPEG cover
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode test jpeg: %v", err)
	}

	track := Track{
		ID:        "cov-1",
		Title:     "Cover Test",
		HasCover:  true,
		CoverExt:  "jpg",
		CreatedAt: time.Now(),
	}
	if err := st.AddTrack(track, buf.Bytes()); err != nil {
		t.Fatalf("AddTrack: %v", err)
	}

	api := NewAPI(st)

	req := httptest.NewRequest(http.MethodGet, "/api/cover/cov-1?size=thumb", nil)
	rec := httptest.NewRecorder()
	api.handleCover(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header to be set")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %s", ct)
	}

	decoded, _, err := image.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumb response: %v", err)
	}
	if decoded.Bounds().Dx() != 128 || decoded.Bounds().Dy() != 128 {
		t.Fatalf("expected 128x128 thumb, got %dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	// Second request with If-None-Match -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/api/cover/cov-1?thumb=1", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	api.handleCover(rec304, req304)

	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}
}
