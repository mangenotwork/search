package apperr

import (
	"errors"
	"fmt"
	"testing"
)

func TestFromUnknownIsInternal(t *testing.T) {
	ae := From(errors.New("boom"))
	if ae.Code != CodeInternal || ae.HTTPStatus != 500 {
		t.Fatalf("未知错误应映射 500，实际: %+v", ae)
	}
	if ae.Message != "内部错误" {
		t.Fatalf("不应泄露内部细节，实际: %q", ae.Message)
	}
}

func TestFromKeepsKnown(t *testing.T) {
	ae := From(fmt.Errorf("wrap: %w", ErrNotFound))
	if ae.Code != CodeNotFound || ae.HTTPStatus != 404 {
		t.Fatalf("ErrNotFound 映射错误: %+v", ae)
	}
}

func TestNewStatus(t *testing.T) {
	ae := New(CodeConflict, "冲突", nil)
	if ae.HTTPStatus != 409 {
		t.Fatalf("409 状态错误: %d", ae.HTTPStatus)
	}
	ae = New(CodeOK, "ok", nil)
	if ae.HTTPStatus != 200 {
		t.Fatalf("CodeOK 状态错误: %d", ae.HTTPStatus)
	}
}

func TestErrorUnwrap(t *testing.T) {
	cause := errors.New("cause")
	ae := New(CodeBadRequest, "bad", cause)
	if !errors.Is(ae, cause) {
		t.Fatal("Unwrap 未生效")
	}
}
