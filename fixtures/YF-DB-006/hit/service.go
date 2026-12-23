//go:build ignore

package service

import "gorm.io/gorm"

func Run(db *gorm.DB, row any) {
	_ = db.Save(row)
	_ = db.Find(&[]struct{}{})
}
