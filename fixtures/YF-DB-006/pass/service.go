//go:build ignore

package service

import "gorm.io/gorm"

func Run(db *gorm.DB, row any) {
	_ = db.First(&row)
	_ = db.Limit(100).Find(&[]struct{}{})
}
