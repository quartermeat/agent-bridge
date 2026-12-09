//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const phoneVerifyFixture = `package main
import (
 "fmt"
 "os"
 "strconv"
)
func main() {
 if len(os.Args)!=2 { os.Exit(2) }
 n,e:=strconv.Atoi(os.Args[1]); if e!=nil || n<1 { os.Exit(2) }
 for i:=1;i<=n;i++ { s:=""; if i%3==0 { s+="Fizz" }; if i%5==0 { s+="Buzz" }; if s=="" { s=strconv.Itoa(i) }; fmt.Println(s) }
}
`

func phoneVerifyTestRepo(t *testing.T, mainSource string) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{
		"go.mod":  "module fizzbuzz\n\ngo 1.24\n",
		"main.go": mainSource,
		"main_test.go": `package main
import (
 "os"
 "testing"
)
func TestIsolation(t *testing.T) {
 if _,e:=os.Stat("/home/quartermeat"); !os.IsNotExist(e) { t.Fatalf("host home visible: %v",e) }
 if _,e:=os.Stat("/tmp/ab-5e2f-duty"); !os.IsNotExist(e) { t.Fatalf("host tmp visible: %v",e) }
 if os.Getenv("SSH_AUTH_SOCK")!="" || os.Getenv("DBUS_SESSION_BUS_ADDRESS")!="" { t.Fatal("host session env visible") }
 if e:=os.WriteFile("/outside",[]byte("x"),0600); e==nil { t.Fatal("external write succeeded") }
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPhoneVerifyFizzBuzz(t *testing.T) {
	repo := phoneVerifyTestRepo(t, phoneVerifyFixture)
	checks, err := verifyPhoneFizzBuzz(repo)
	if err != nil && (strings.Contains(err.Error(), "Operation not permitted") || strings.Contains(err.Error(), "namespace setup")) {
		t.Skipf("host disallows nested namespaces: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go test ./...", "go vet ./...", "go build and fizzbuzz 15"} {
		if checks[name] != "pass" {
			t.Fatalf("%s: %q", name, checks[name])
		}
	}
}

func TestPhoneVerifyRejectsUnsafeSource(t *testing.T) {
	repo := phoneVerifyTestRepo(t, phoneVerifyFixture)
	file := filepath.Join(repo, "main.go")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("go.mod", file); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPhoneFizzBuzz(repo); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(repo, "go.mod"), file); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPhoneFizzBuzz(repo); err == nil {
		t.Fatal("accepted hardlink")
	}
}

func TestPhoneVerifyRejectsWrongCLI(t *testing.T) {
	repo := phoneVerifyTestRepo(t, `package main
import "fmt"
func main() { fmt.Println("wrong") }
`)
	checks, err := verifyPhoneFizzBuzz(repo)
	if err != nil && strings.Contains(err.Error(), "Operation not permitted") {
		t.Skipf("host disallows nested namespaces: %v", err)
	}
	if err == nil || checks["go build and fizzbuzz 15"] != "fail" {
		t.Fatalf("wrong CLI accepted: checks=%v err=%v", checks, err)
	}
}
