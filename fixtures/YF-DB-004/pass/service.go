//go:build ignore

package service

import "gorm.io/gorm"

func Save(db *gorm.DB, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		_ = tx.Create(row)
		return nil
	})
}
