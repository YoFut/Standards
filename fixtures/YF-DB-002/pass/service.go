//go:build ignore

package service

import "gorm.io/gorm"

func Run(db *gorm.DB, id int) {
	_ = db.Where("id = ?", id).Delete(&struct{}{})
}
