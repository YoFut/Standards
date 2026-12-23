//go:build ignore

package service

import "gorm.io/gorm"

func Update(db *gorm.DB, id int, version int) {
	db.Model(&struct{}{}).Where("id = ? AND version = ?", id, version).Update("x", 1)
}
