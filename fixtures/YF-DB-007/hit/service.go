//go:build ignore

package service

import "gorm.io/gorm"

type OrderEntity struct {
	ID int `gorm:"primaryKey"`
}

type ctx struct{}

func (c *ctx) ShouldBindJSON(v any) error { return nil }

func Create(db *gorm.DB, c *ctx) error {
	var order OrderEntity
	if err := c.ShouldBindJSON(&order); err != nil {
		return err
	}
	_ = db.Create(&order)
	return nil
}
