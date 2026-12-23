//go:build ignore

package service

import "gorm.io/gorm"

type OrderEntity struct {
	ID int `gorm:"primaryKey"`
}

type OrderRequest struct {
	ID int
}

type ctx struct{}

func (c *ctx) ShouldBindJSON(v any) error { return nil }

func Create(db *gorm.DB, c *ctx) error {
	var req OrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return err
	}
	order := OrderEntity{ID: req.ID}
	_ = db.Create(&order)
	return nil
}
