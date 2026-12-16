package db

import (
	"errors"
	"slices"
	"testing"
)

func TestCheckModels(t *testing.T) {
	if err := checkModels([]string{"cude", "rode"}, "rode,cude"); err != nil {
		t.Fatal(err)
	}
	var denied *ModelNotAllowedError
	if err := checkModels([]string{"cude"}, "cude,tilde,dude"); !errors.As(err, &denied) || !slices.Equal(denied.Models, []string{"tilde", "dude"}) {
		t.Fatalf("err = %v", err)
	}
	if err := checkModels(nil, "cude"); !errors.As(err, &denied) {
		t.Fatalf("un proyecto sin modelos debe rechazar: %v", err)
	}
}
