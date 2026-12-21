//go:build ignore

package service

import "errors"

func Save() error {
	if err := doWrite(); err != nil {
		return err
	}
	return nil
}

func doWrite() error { return errors.New("x") }
