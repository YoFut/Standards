//go:build ignore

package service

import "gorm.io/gorm"

func Save(db *gorm.DB, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		alias := tx
		_ = alias.Create(row)
		return nil
	})
}
