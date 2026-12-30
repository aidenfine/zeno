package aof

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"time"
	"zeno/src/resp"
)

func NewAof(path string) (*Aof, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		return nil, err
	}
	aof := &Aof{
		File:    f,
		Rd:      bufio.NewReader(f),
		ErrChan: make(chan error, 1),
	}
	go func() {
		for {
			aof.Mu.Lock()
			err := aof.File.Sync()
			aof.Mu.Unlock()
			if err != nil {
				aof.ErrChan <- fmt.Errorf("AOF sync failed: %w", err)
				return
			}
			time.Sleep(time.Second)
		}

	}()
	return aof, nil
}
func (aof *Aof) Close() error {
	aof.Mu.Lock()
	defer aof.Mu.Unlock()
	return aof.File.Close()
}
func (aof *Aof) Write(value resp.Value) error {
	aof.Mu.Lock()
	defer aof.Mu.Unlock()
	_, err := aof.File.Write(value.Marshal())
	if err != nil {
		return err
	}
	return nil
}

func (aof *Aof) Read(callback func(value resp.Value)) error {
	aof.Mu.Lock()
	defer aof.Mu.Unlock()
	response := resp.NewResp(aof.File)
	for {
		value, err := response.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		callback(value)
	}
	return nil
}
