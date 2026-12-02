package main

import (
	"crypto/ed25519"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func main() {
	server, err := startTestSFTPServer()
	if err != nil {
		panic(err)
	}

	fmt.Printf("serving SFTP server at: %v\n", server.address)

	time.Sleep(time.Hour)
}

type testSFTPServer struct {
	address string
	dir     string

	mu    sync.Mutex
	conns []net.Conn
	live  int
}

func startTestSFTPServer() (srv *testSFTPServer, err error) {
	_, key, err := ed25519.GenerateKey(nil) // do we need this
	if err != nil {
		return nil, err
	}

	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}

	conf := &ssh.ServerConfig{NoClientAuth: true}
	conf.AddHostKey(signer)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	srv = &testSFTPServer{
		address: l.Addr().String(),
		dir:     wd + "/files",
	}
	//defer func() {
	//	_ = l.Close()
	//	srv.dropConnections()
	//}()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil { // should be a t.require?
				return
			}
			srv.mu.Lock()
			srv.conns = append(srv.conns, conn)
			srv.mu.Unlock()
			go srv.serve(conn, conf)
		}
	}()

	return
}

func (s *testSFTPServer) serve(conn net.Conn, conf *ssh.ServerConfig) (err error) {
	sconn, chans, reqs, err := ssh.NewServerConn(conn, conf)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.live++
	s.mu.Unlock()

	go func() {
		_ = sconn.Wait()
		s.mu.Lock()
		s.live--
		s.mu.Unlock()
	}()
	go ssh.DiscardRequests(reqs)

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported channel type")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}

		go func() {
			for req := range chReqs {
				ok := req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp"
				_ = req.Reply(ok, nil)
				if ok {
					go func() {
						srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(s.dir))
						if err != nil {
							_ = ch.Close()
							return
						}
						_ = srv.Serve()
						_ = srv.Close()
					}()
				}
			}
		}()
	}

	return nil
}

func (s *testSFTPServer) dropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

func (s *testSFTPServer) liveConns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}
