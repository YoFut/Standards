//go:build ignore

package service

import "gorm.io/gorm"

func Update(db *gorm.DB, id int, version int) error {
	res := db.Model(&struct{}{}).Where("id = ? AND version = ?", id, version).Update("x", 1)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
