package gopostgres

import (
	"context"
	"testing"

	"gorm.io/gorm"
)

func TestWithTransactionWithoutDatabase(t *testing.T) {
	err := (&trx{}).WithTransaction(context.Background(), func(tx *gorm.DB) error {
		t.Fatal("fn must not run without a database")
		return nil
	})
	if err == nil {
		t.Fatal("expected an error when no database is set")
	}
}

func TestNewGoPostgresTransactionReturnsSeparateInstances(t *testing.T) {
	a := NewGoPostgresTransaction(&gorm.DB{}).(*trx)
	dbA := a.db
	b := NewGoPostgresTransaction(&gorm.DB{}).(*trx)

	if a == b {
		t.Fatal("each call must return its own instance")
	}
	if a.db != dbA {
		t.Fatal("an earlier helper must keep its own database")
	}
	if GoTransaction("") != GoPostgresTransactionInterface(b) {
		t.Fatal(`GoTransaction("") must return the latest default`)
	}
}

func TestGoTransactionByName(t *testing.T) {
	db := &gorm.DB{}
	SetupPostgreTransaction(map[string]*gorm.DB{"reporting": db})
	got, err := GetPostgreTransaction("reporting")
	if err != nil || got.db != db {
		t.Fatalf("GetPostgreTransaction = %v, %v", got, err)
	}
	if GoTransaction("missing") != nil {
		t.Fatal("unknown name must return nil")
	}
}
