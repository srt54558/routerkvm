//go:build jetkvm_openwrt

package kvm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// The web UID owns one private identity file, not its parent router configuration,
// TLS key, installer seed or OS hostname. Do not serialize this type in an HTTP response.
type openWrtIdentity struct {
	Onboarding bool   `json:"onboarding,omitempty"`
	Version    int    `json:"version"`
	DeviceID   string `json:"deviceId"`
	Name       string `json:"displayName"`
	Verifier   string `json:"verifier"`
	Generation string `json:"credentialGeneration"`
}

var currentIdentity atomic.Pointer[openWrtIdentity]

func OpenWrtCredentialGeneration() string {
	if s := currentIdentity.Load(); s != nil {
		return s.Generation
	}
	return ""
}
func validDisplayName(s string) bool {
	if !utf8.ValidString(s) || s != strings.TrimSpace(s) || utf8.RuneCountInString(s) > 63 || len(s) == 0 {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
func validID(s string) bool {
	if len(s) < 1 || len(s) > 96 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
func validateCredential(st *openWrtIdentity) error {
	cost, e := bcrypt.Cost([]byte(st.Verifier))
	gen, ge := uuid.Parse(st.Generation)
	if st.Version != 1 || !validID(st.DeviceID) || !validDisplayName(st.Name) || len(st.Verifier) != 60 || e != nil || cost < bcrypt.MinCost || cost > 14 || ge != nil || gen == uuid.Nil || gen.Version() != 4 {
		return errors.New("invalid app identity")
	}
	return nil
}
func identityPath(configFile string) string {
	return filepath.Join(filepath.Dir(configFile), "identity.json")
}
func privateDir(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("identity directory is not private")
	}
	return nil
}
func loadIdentity(path string) (*openWrtIdentity, error) {
	if e := privateDir(filepath.Dir(path)); e != nil {
		return nil, e
	}
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4096 {
		return nil, errors.New("invalid app identity file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		return nil, errors.New("app identity changed while opening")
	}
	var s openWrtIdentity
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if e = d.Decode(&s); e != nil {
		return nil, errors.New("invalid app identity JSON")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, errors.New("trailing app identity data")
	}
	if e = validateCredential(&s); e != nil {
		return nil, e
	}
	return &s, nil
}
func saveIdentity(path string, s *openWrtIdentity, first bool) error {
	if e := validateCredential(s); e != nil {
		return e
	}
	if e := privateDir(filepath.Dir(path)); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".jetkvm-identity-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = json.NewEncoder(f).Encode(s); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if first {
		e = os.Link(tmp, path)
	} else {
		e = os.Rename(tmp, path)
	}
	if e != nil {
		return e
	}
	// After publication we must update memory, including revocation, even on a
	// directory fsync error. The owner gets a diagnostic, never verifier/username.
	if e = syncDirectory(filepath.Dir(path)); e != nil {
		logger.Warn().Msg("app identity committed; directory sync failed")
	}
	return nil
}

// Read-only gate. A malformed record is not an invitation to reprovision.
func OpenWrtIdentityProvisioned(configFile string) (bool, error) {
	_, err := loadIdentity(identityPath(configFile))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// Compatibility gate for rollback to a package that used only the original
// root-provisioned bcrypt file. Never fall back to a revoked old password.
func CheckOpenWrtLegacyRollback(configFile, legacyVerifier string) error {
	s, e := loadIdentity(identityPath(configFile))
	if e != nil {
		return e
	}
	if s.Verifier != legacyVerifier {
		return errors.New("retired bootstrap credential: legacy rollback requires explicit owner recovery")
	}
	return nil
}

// Explicit offline provisioning only. Repeated installs never reset a rotated
// password or the revocation generation. Missing/invalid state at service start
// is an error, not a reason to fall back to default/installer credentials.
func ProvisionOpenWrtIdentity(configFile, seedHash, oldDeviceID, display string) error {
	path := identityPath(configFile)
	if _, e := loadIdentity(path); e == nil {
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	id := oldDeviceID
	if id == "" {
		id = "routerkvm-" + uuid.NewString()
	}
	if display == "" {
		display = "RouterKVM"
	}
	s := &openWrtIdentity{Onboarding: oldDeviceID == "", Version: 1, DeviceID: id, Name: display, Verifier: seedHash, Generation: uuid.NewString()}
	if e := saveIdentity(path, s, true); e != nil {
		if os.IsExist(e) {
			_, e = loadIdentity(path)
			return e
		}
		return e
	}
	return nil
}

func commitLocalPasswordChange(c *gin.Context, hash string) error {
	previous := currentIdentity.Load()
	if previous == nil {
		return errors.New("missing app identity")
	}
	next := *previous
	next.Onboarding = false
	next.Verifier = hash
	next.Generation = uuid.NewString()
	if e := saveIdentity(identityPath(configPath), &next, false); e != nil {
		return e
	}
	// Save credential+bearer epoch as one durable change before invalidating
	// the old cookie and issuing a new session to the authenticated caller.
	currentIdentity.Store(&next)
	config.HashedPassword = next.Verifier
	revokeOtherOwnerSessions("")
	if !issueOwnerLogin(c) {
		return errors.New("could not create replacement login")
	}
	return nil
}
func confirmOldPassword(c *gin.Context, old string) bool {
	switch result, retry := checkPassword(c, old); result {
	case passwordCorrect:
		return true
	case passwordLockedOut:
		sendTooManyAttemptsThenAbort(c, retry)
	default:
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Incorrect old password"})
	}
	return false
}
func setOpenWrtDisplayName(c *gin.Context) {
	var p struct {
		Name string `json:"name"`
	}
	if e := c.ShouldBindJSON(&p); e != nil || !validDisplayName(p.Name) {
		c.JSON(400, gin.H{"error": "Use 1–63 printable characters for the display name"})
		return
	}
	s := *currentIdentity.Load()
	s.Name = p.Name
	if e := saveIdentity(identityPath(configPath), &s, false); e != nil {
		c.JSON(500, gin.H{"error": "Could not save display name"})
		return
	}
	currentIdentity.Store(&s)
	c.JSON(200, gin.H{"name": s.Name})
}
func initOpenWrtIdentity(o OpenWrtOptions) (*openWrtIdentity, error) {
	s, e := loadIdentity(identityPath(o.ConfigPath))
	if e != nil {
		return nil, fmt.Errorf("read provisioned app identity: %w", e)
	}
	return s, nil
}
