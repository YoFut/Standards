//go:build ignore

package service

import "gorm.io/gorm"

func Query(db *gorm.DB, id int) {
	_ = db.Where("id = ?", id).Find(&[]struct{}{})
	_ = db.Order("id desc").Find(&[]struct{}{})
}
