//go:build ignore

package service

import (
	"gorm.io/gorm"
	"net/http"
)

func Save(db *gorm.DB, url string, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		_, _ = http.Get(url)
		_ = tx.Create(row)
		return nil
	})
}
