package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Updates come only from this project's own releases on GitHub. The page asks
// for the newest version number when it opens (unless that is switched off), and
// nothing is downloaded until the user says so.
const repo = "Kaplow/CapeBuilder"

var api, files = "https://api.github.com/repos/" + repo + "/releases/latest", "https://github.com/" + repo + "/releases/download/"

type release struct {
	Tag    string `json:"tag_name"`
	Notes  string `json:"body"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

var errNone = errors.New("There is no version online yet.")

var verLine = regexp.MustCompile(`const VER='([0-9.]+)'`)

// version is the VER line in app.html.
func version(page []byte) string {
	if m := verLine.FindSubmatch(page); m != nil {
		return string(m[1])
	}
	return "0"
}

func newer(a, b string) bool {
	x, y := strings.Split(strings.TrimLeft(a, "vV"), "."), strings.Split(strings.TrimLeft(b, "vV"), ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return p > q
		}
	}
	return false
}

func get(u string, max int64, wait time.Duration) ([]byte, int, error) {
	r, e := http.NewRequest("GET", u, nil)
	if e != nil {
		return nil, 0, e
	}
	r.Header.Set("User-Agent", "CapeBuilder")
	x, e := (&http.Client{Timeout: wait}).Do(r)
	if e != nil {
		return nil, 0, errors.New("GitHub could not be reached. Check your internet connection.")
	}
	defer x.Body.Close()
	b, e := io.ReadAll(io.LimitReader(x.Body, max+1))
	if e == nil && int64(len(b)) > max {
		e = errors.New("The download is bigger than it should be.")
	}
	return b, x.StatusCode, e
}

func latest() (r release, e error) {
	b, code, e := get(api, 4<<20, 20*time.Second)
	if e != nil {
		return
	}
	switch {
	case code == 404:
		return r, errNone
	case code == 403 || code == 429:
		return r, errors.New("GitHub is limiting requests right now. Try again in an hour.")
	case code != 200:
		return r, fmt.Errorf("GitHub answered with an error (%d). Try again later.", code)
	}
	if e = json.Unmarshal(b, &r); e != nil || r.Tag == "" {
		e = errors.New("GitHub's answer could not be read. Try again later.")
	}
	return
}

func (a *app) checkUpdate() ([]byte, error) {
	r, e := latest()
	if e == errNone {
		return json.Marshal(map[string]any{"none": true})
	}
	if e != nil {
		return nil, e
	}
	n := strings.TrimSpace(r.Notes)
	if c := []rune(n); len(c) > 3000 {
		n = string(c[:3000]) + "…"
	}
	return json.Marshal(map[string]any{"latest": strings.TrimLeft(r.Tag, "vV"), "newer": newer(r.Tag, a.ver), "notes": n})
}

// install downloads the newest release, checks it against the fingerprint
// GitHub lists for it, and puts it in place of this program.
func (a *app) install() error {
	r, e := latest()
	if e != nil {
		return e
	}
	if !newer(r.Tag, a.ver) {
		return errors.New("You already have the newest version.")
	}
	for _, f := range r.Assets {
		if !strings.HasSuffix(strings.ToLower(f.Name), "windows.zip") {
			continue
		}
		if !strings.HasPrefix(f.URL, files) {
			return errors.New("The download is not from Cape Builder's own page.")
		}
		want, ok := strings.CutPrefix(f.Digest, "sha256:")
		if !ok {
			return errors.New("GitHub has no fingerprint for this download, so it can't be checked.")
		}
		b, code, e := get(f.URL, 200<<20, 10*time.Minute)
		if e != nil {
			return e
		}
		if code != 200 {
			return fmt.Errorf("The download failed (%d).", code)
		}
		if h := sha256.Sum256(b); !strings.EqualFold(hex.EncodeToString(h[:]), want) {
			return errors.New("The download was damaged. Try again.")
		}
		x, e := unpack(b)
		if e != nil {
			return e
		}
		return swap(a.exe, x)
	}
	return errors.New("That version has no Windows download yet. Try again later.")
}

func unpack(b []byte) ([]byte, error) {
	z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if e != nil {
		return nil, errors.New("The download could not be opened.")
	}
	for _, f := range z.File {
		if !strings.EqualFold(filepath.Base(f.Name), "Cape Builder.exe") {
			continue
		}
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		defer r.Close()
		x, e := io.ReadAll(io.LimitReader(r, 300<<20))
		if e != nil {
			return nil, e
		}
		if len(x) < 1<<20 || string(x[:2]) != "MZ" {
			return nil, errors.New("The download does not hold a working Cape Builder.")
		}
		return x, nil
	}
	return nil, errors.New("Cape Builder was not found in the download.")
}

// swap puts the new program in place. Windows lets a running program be
// renamed but not replaced, so the old one steps aside first.
func swap(exe string, b []byte) error {
	n, o := exe+".new", exe+".old"
	os.Remove(o)
	if e := os.WriteFile(n, b, 0o755); e != nil {
		os.Remove(n)
		return errors.New("Cape Builder can't write to its own folder. " + plain(e).Error())
	}
	if e := os.Rename(exe, o); e != nil {
		os.Remove(n)
		return errors.New("Cape Builder could not be replaced. " + plain(e).Error())
	}
	if e := os.Rename(n, exe); e != nil {
		os.Rename(o, exe)
		os.Remove(n)
		return errors.New("Cape Builder could not be replaced. " + plain(e).Error())
	}
	return nil
}

func (a *app) reopen() {
	if e := exec.Command(a.exe).Start(); e != nil {
		message("The new version is in place. Open Cape Builder again to use it.")
	}
}

// sweep clears the previous program once it has finished closing.
func sweep(exe string) {
	for i := 0; i < 20; i++ {
		if e := os.Remove(exe + ".old"); e == nil || os.IsNotExist(e) {
			return
		}
		time.Sleep(time.Second)
	}
}
