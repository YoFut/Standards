//go:build ignore

package service

import "gorm.io/gorm"

func Run(db *gorm.DB) {
	_ = db.Unscoped().Delete(&struct{}{})
	_ = db.AutoMigrate(&struct{}{})
}
