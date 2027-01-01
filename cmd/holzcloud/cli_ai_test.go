// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/ai"
)

// "holzcloud ai key create" grants the customers in orders only when asked to.
func TestAIKeyCreateCustomerData(t *testing.T) {
	t.Setenv("HOLZCLOUD_DATA_DIR", t.TempDir())

	for _, args := range [][]string{
		{"key", "create", "-name", "ohne", "-level", "admin"},
		{"key", "create", "-name", "mit", "-level", "read", "-customer-data"},
		{"key", "list"},
	} {
		if err := cmdAI(args); err != nil {
			t.Fatalf("ai %v: %v", args, err)
		}
	}

	_, database, err := openForCLI()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	keys, err := ai.NewStore(database).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("%d keys, want 2", len(keys))
	}
	for _, k := range keys {
		if want := k.Name == "mit"; k.CustomerData != want {
			t.Errorf("key %q: customer data %v, want %v", k.Name, k.CustomerData, want)
		}
	}
}
