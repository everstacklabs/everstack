//go:build !enterprise && !dev && !internal

package pricing

import (
	"context"
	"math/big"
	"time"

	"github.com/jmoiron/sqlx"
)

// A self-hosted deployment has no Everstack-hosted price book. No database
// row, including one restored from another edition, can supply one. Report
// resource quantities and leave unavailable monetary values unset.
type Cache struct{}
type Book struct{}

func NewCache(*sqlx.DB) *Cache                  { return &Cache{} }
func (*Cache) Run(context.Context, func(error)) {}
func (*Cache) Reload(context.Context) error     { return nil }
func (*Cache) ForMonth(time.Time) *Book         { return nil }
func (*Cache) Pinned(time.Time, Pin) *Book      { return nil }
func (*Book) Pin() Pin                          { return Pin{} }
func (*Book) Project(SandboxRates) *Projection  { return nil }
func (*Book) Value(Measurement) *big.Rat        { return nil }
