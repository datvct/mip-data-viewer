package auth

import (
	"bufio"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Service owns local accounts, session signing and login throttling.
type Service struct {
	usersFile   string
	secret      []byte
	trustProxy  bool
	userMu      sync.Mutex
	failMu      sync.Mutex
	fails       map[string]*failInfo
	globalFails struct {
		start  time.Time
		n      int
		strict time.Time
	}
}

func New(baseDir string, trustProxy bool) *Service {
	auth := &Service{
		usersFile:  filepath.Join(baseDir, "data", "users.json"),
		trustProxy: trustProxy,
		fails:      make(map[string]*failInfo),
	}
	secretFile := filepath.Join(baseDir, "data", ".session-secret")
	os.MkdirAll(filepath.Dir(auth.usersFile), 0o755)
	if b, err := os.ReadFile(secretFile); err == nil && len(b) >= 32 {
		auth.secret = b
	} else {
		auth.secret = make([]byte, 32)
		rand.Read(auth.secret)
		os.WriteFile(secretFile, auth.secret, 0o600)
	}
	return auth
}

// BootstrapAdmin sets the initial admin password. Existing installations keep their password.
func (auth *Service) BootstrapAdmin(password string) (bool, error) {
	if password == "" || auth.findUser("admin") != nil {
		return false, nil
	}
	if err := auth.setRolePassword("admin", password); err != nil {
		return false, err
	}
	return true, nil
}

func (auth *Service) HasUsers() bool { return len(auth.loadUsers()) > 0 }

type user struct {
	Name    string `json:"name"`
	Role    string `json:"role"` // admin | viewer
	Salt    string `json:"salt"`
	Hash    string `json:"hash"`
	Stamp   string `json:"stamp"` // đổi khi đổi mật khẩu -> phiên cũ hết hiệu lực
	Created string `json:"created"`
}

type failInfo struct {
	n     int
	until time.Time
}

// stdin dùng chung cho mọi lần hỏi mật khẩu (tạo mới mỗi lần sẽ làm mất dòng đã đọc sẵn).
var stdin = bufio.NewReader(os.Stdin)

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (auth *Service) loadUsers() []user {
	b, err := os.ReadFile(auth.usersFile)
	if err != nil {
		return nil
	}
	var u []user
	json.Unmarshal(b, &u)
	return u
}

func (auth *Service) saveUsers(u []user) error {
	sort.Slice(u, func(i, j int) bool { return u[i].Name < u[j].Name })
	b, _ := json.MarshalIndent(u, "", "  ")
	tmp := auth.usersFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, auth.usersFile)
}

func hashPw(pw, salt string) string {
	k, _ := pbkdf2.Key(sha256.New, pw, []byte(salt), pbkdfIter, 32)
	return hex.EncodeToString(k)
}

func checkPw(pw string) error {
	if len([]rune(pw)) < 8 {
		return errors.New("mật khẩu cần ít nhất 8 ký tự")
	}
	return nil
}

// Chỉ có 2 "tài khoản" cố định theo vai trò: admin (mật khẩu quản trị) và viewer (mật khẩu xem).
func roleLabel(role string) string {
	if role == "admin" {
		return "Quản trị"
	}
	return "Người xem"
}

// setRolePassword đặt mật khẩu cho một vai trò (admin | viewer).
func (auth *Service) setRolePassword(role, pw string) error {
	if role != "admin" && role != "viewer" {
		return errors.New("vai trò phải là admin hoặc viewer")
	}
	if err := checkPw(pw); err != nil {
		return err
	}
	auth.userMu.Lock()
	defer auth.userMu.Unlock()
	us := auth.loadUsers()
	for _, u := range us {
		if u.Role != role && subtle.ConstantTimeCompare([]byte(hashPw(pw, u.Salt)), []byte(u.Hash)) == 1 {
			return errors.New("mật khẩu xem và mật khẩu quản trị phải khác nhau")
		}
	}
	salt := randHex(16)
	nu := user{Name: role, Role: role, Salt: salt, Hash: hashPw(pw, salt), Stamp: randHex(8), Created: time.Now().Format("2006-01-02 15:04")}
	for i, u := range us {
		if u.Role == role {
			us[i] = nu
			return auth.saveUsers(us)
		}
	}
	return auth.saveUsers(append(us, nu))
}

// disableViewer tắt mật khẩu xem (chỉ quản trị vào được website).
func (auth *Service) disableViewer() error {
	auth.userMu.Lock()
	defer auth.userMu.Unlock()
	us := auth.loadUsers()
	out := us[:0]
	for _, u := range us {
		if u.Role != "viewer" {
			out = append(out, u)
		}
	}
	return auth.saveUsers(out)
}

func (auth *Service) findUser(name string) *user {
	for _, u := range auth.loadUsers() {
		if u.Name == name {
			return &u
		}
	}
	return nil
}

// matchPassword trả về vai trò khớp với mật khẩu (luôn kiểm tra hết để thời gian xử lý như nhau).
func (auth *Service) matchPassword(pw string) *user {
	var hit *user
	us := auth.loadUsers()
	for i := range us {
		if subtle.ConstantTimeCompare([]byte(hashPw(pw, us[i].Salt)), []byte(us[i].Hash)) == 1 && hit == nil {
			hit = &us[i]
		}
	}
	if len(us) == 0 {
		hashPw(pw, "x")
	}
	return hit
}

func readPassword(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	exec.Command("stty", "-echo").Run()
	defer func() { exec.Command("stty", "echo").Run(); fmt.Fprintln(os.Stderr) }()
	s, _ := stdin.ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

func (auth *Service) PasswordCLI(args []string) {
	usage := `Đặt mật khẩu vào website:
  ./crawl-viewer password admin        đặt mật khẩu quản trị (xem + nạp dữ liệu + đổi mật khẩu)
  ./crawl-viewer password viewer       đặt mật khẩu xem (chỉ xem dữ liệu)
  ./crawl-viewer password viewer off   tắt mật khẩu xem (chỉ quản trị vào được)`
	if len(args) == 0 || (args[0] != "admin" && args[0] != "viewer") {
		fmt.Println(usage)
		os.Exit(2)
	}
	var err error
	if len(args) > 1 && args[1] == "off" && args[0] == "viewer" {
		err = auth.disableViewer()
	} else {
		pw := readPassword("Mật khẩu mới: ")
		if pw2 := readPassword("Nhập lại: "); pw != pw2 {
			err = errors.New("hai lần nhập không khớp")
		} else {
			err = auth.setRolePassword(args[0], pw)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Lỗi:", err)
		os.Exit(1)
	}
	fmt.Println("Đã lưu. Mọi phiên đăng nhập cũ của vai trò này đã bị đăng xuất.")
}
