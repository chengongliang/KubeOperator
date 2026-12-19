package ssh

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

func startTestSFTPServer(t *testing.T, user, password string) (string, int, func()) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}

	serverCfg := &gossh.ServerConfig{
		PasswordCallback: func(c gossh.ConnMetadata, pass []byte) (*gossh.Permissions, error) {
			if c.User() == user && string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("rejected")
		},
	}
	serverCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				_, chans, reqs, err := gossh.NewServerConn(nc, serverCfg)
				if err != nil {
					return
				}
				go gossh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(gossh.UnknownChannelType, "unsupported")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						return
					}
					go func(in <-chan *gossh.Request) {
						for req := range in {
							if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
								_ = req.Reply(true, nil)
								srv, err := sftp.NewServer(ch)
								if err == nil {
									_ = srv.Serve()
									_ = srv.Close()
								}
								return
							}
							_ = req.Reply(false, nil)
						}
					}(requests)
				}
			}(conn)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return tcpAddr.IP.String(), tcpAddr.Port, func() { _ = ln.Close() }
}

func TestSSH_DownloadFile_Streaming(t *testing.T) {
	host, port, stop := startTestSFTPServer(t, "root", "testpass")
	defer stop()

	tmpDir := t.TempDir()
	remoteFile := filepath.Join(tmpDir, "remote-etcd-snapshot.db")
	// 2 MiB pseudo-random payload to verify chunked 32KB io.CopyBuffer streaming.
	payload := make([]byte, 2*1024*1024+137)
	if _, err := io.ReadFull(rand.Reader, payload); err != nil {
		t.Fatalf("read rand: %v", err)
	}
	if err := os.WriteFile(remoteFile, payload, 0644); err != nil {
		t.Fatalf("write remote file: %v", err)
	}
	wantSum := sha256.Sum256(payload)

	client, err := New(&Config{
		User:        "root",
		Host:        host,
		Port:        port,
		Password:    "testpass",
		DialTimeOut: 5 * time.Second,
		Retry:       1,
	})
	if err != nil {
		t.Fatalf("ssh.New failed: %v", err)
	}

	localFile := filepath.Join(tmpDir, "out", "etcd-snapshot.db")
	if err := client.DownloadFile(remoteFile, localFile); err != nil {
		t.Fatalf("DownloadFile failed: %v", err)
	}

	gotBytes, err := os.ReadFile(localFile)
	if err != nil {
		t.Fatalf("read local file: %v", err)
	}
	gotSum := sha256.Sum256(gotBytes)
	if !bytes.Equal(gotSum[:], wantSum[:]) {
		t.Fatalf("sha256 mismatch after SFTP stream download")
	}
	if _, err := os.Stat(localFile + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected temp file %s.tmp to be removed after atomic rename", localFile)
	}

	// Empty remote file must be rejected.
	emptyRemote := filepath.Join(tmpDir, "empty.db")
	if err := os.WriteFile(emptyRemote, nil, 0644); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	emptyLocal := filepath.Join(tmpDir, "out", "empty.db")
	if err := client.DownloadFile(emptyRemote, emptyLocal); err == nil {
		t.Fatalf("expected error for empty remote file")
	}
}
