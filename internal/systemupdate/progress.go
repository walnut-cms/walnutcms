package systemupdate

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *Agent) progressSecret() ([]byte, error) {
	path := filepath.Join(a.config.StateDir, "progress.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		file, createErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(createErr, os.ErrExist) {
			return os.ReadFile(path)
		}
		if createErr != nil {
			return nil, createErr
		}
		_, writeErr := file.Write(key)
		err = errors.Join(writeErr, file.Sync(), file.Close())
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid progress signing key")
	}
	return key, nil
}

func (a *Agent) progressToken(id string, expiry int64) (string, error) {
	key, err := a.progressSecret()
	if err != nil {
		return "", err
	}
	expires := strconv.FormatInt(expiry, 10)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(id + ":" + expires))
	return expires + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

func (a *Agent) progressURL(id string) (string, error) {
	base := a.config.Deployment.PublicStatusURL
	if base == "" {
		return "", nil
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("public progress URL must use HTTPS")
	}
	token, err := a.progressToken(id, time.Now().Add(48*time.Hour).Unix())
	if err != nil {
		return "", err
	}
	return strings.TrimRight(base, "/") + "/progress/" + id + "#" + token, nil
}

func (a *Agent) ProgressHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /progress/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !validOperationID(r.PathValue("id")) {
			http.NotFound(w, r)
			return
		}
		nonceBytes := make([]byte, 24)
		if _, err := rand.Read(nonceBytes); err != nil {
			http.Error(w, "Unavailable", http.StatusServiceUnavailable)
			return
		}
		nonce := base64.StdEncoding.EncodeToString(nonceBytes)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(strings.ReplaceAll(progressHTML, "NONCE", nonce)))
	})
	mux.HandleFunc("GET /progress/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		expiryText, _, found := strings.Cut(token, ".")
		expiry, err := strconv.ParseInt(expiryText, 10, 64)
		expected, tokenErr := a.progressToken(id, expiry)
		if !validOperationID(id) || !found || err != nil || tokenErr != nil || expiry < time.Now().Unix() || !hmac.Equal([]byte(token), []byte(expected)) {
			http.Error(w, "This operation status credential is invalid or expired", http.StatusUnauthorized)
			return
		}
		record, err := a.loadTransition(id)
		if err != nil {
			http.Error(w, "Operation unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"operation_id": id, "action": record.Plan.Action, "target_version": record.Plan.TargetVersion, "phase": record.Phase, "error": record.LastError, "updated_at": record.UpdatedAt})
	})
	return mux
}

const progressHTML = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>WalnutCMS release operation</title>
<style nonce="NONCE">body{font:16px system-ui;margin:10vh auto;padding:24px;max-width:640px;color:#222;background:#fafafa}h1{font-size:24px}p{line-height:1.6}small{color:#666}pre{white-space:pre-wrap;overflow-wrap:anywhere}button{padding:8px 16px}</style>
<h1>WalnutCMS release operation</h1><p id="status">Connecting to the release controller…</p><pre id="error"></pre><small id="details"></small>
<script nonce="NONCE">const token=location.hash.slice(1);history.replaceState(null,'',location.pathname);const status=document.getElementById('status'),error=document.getElementById('error'),details=document.getElementById('details');async function poll(){try{const r=await fetch(location.pathname+'/status',{headers:{Authorization:'Bearer '+token},cache:'no-store'});if(!r.ok)throw Error(r.status===401?'This status link has expired. Obtain a new link from the Super Admin or operator.':'Controller unavailable; reconnecting…');const data=await r.json();status.textContent=data.action+' to '+data.target_version+': '+data.phase;error.textContent=data.error||'';details.textContent='Operation '+data.operation_id+' · '+new Date(data.updated_at).toLocaleString();if(data.phase==='complete')return;}catch(e){status.textContent=e.message;}setTimeout(poll,2500);}poll();</script></html>`
