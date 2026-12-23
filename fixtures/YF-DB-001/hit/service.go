//go:build ignore

package service

import "gorm.io/gorm"

func Query(db *gorm.DB, table string) {
	_ = db.Where(table).Find(&[]struct{}{})
	_ = db.Order(table).Find(&[]struct{}{})
}
