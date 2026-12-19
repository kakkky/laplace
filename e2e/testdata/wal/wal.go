// Package wal is an append-only log that acknowledges records before they
// are on stable storage.
package wal

import (
	"bufio"
	"bytes"
	"os"
)

type Log struct{ f *os.File }

func Open(path string) (*Log, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &Log{f: f}, nil
}

// Append commits rec. The bug: it returns before fsync, so a crash can lose
// a record that was reported as committed.
func (l *Log) Append(rec string) error {
	_, err := l.f.WriteString(rec + "\n")
	return err
}

func (l *Log) Close() error { return l.f.Close() }

// Records returns the complete records in the log at path, ignoring a torn
// last line.
func Records(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[:i+1]
	} else {
		b = nil
	}
	var recs []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		recs = append(recs, sc.Text())
	}
	return recs, sc.Err()
}
