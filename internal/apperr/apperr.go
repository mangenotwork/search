// Package apperr 定义统一的业务错误码与 HTTP 状态映射。
package apperr

import (
	"errors"
	"fmt"
)

// Code 是 API 响应里的业务错误码（与 HTTP 状态码同值，0 表示成功）。
type Code int

const (
	CodeOK           Code = 0
	CodeBadRequest   Code = 400
	CodeUnauthorized Code = 401
	CodeForbidden    Code = 403
	CodeNotFound     Code = 404
	CodeConflict     Code = 409
	CodeTooLarge     Code = 413
	CodeRateLimited  Code = 429
	CodeInternal     Code = 500
	CodeTimeout      Code = 504
)

// Error 携带业务码与可展示信息。
type Error struct {
	Code       Code
	HTTPStatus int
	Message    string
	Cause      error
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Cause }

// New 构造一个错误；HTTP 状态默认与 Code 相同（500 及以上统一 500）。
func New(code Code, msg string, cause error) *Error {
	status := int(code)
	switch {
	case code == CodeOK:
		status = 200
	case status < 400 || status > 599:
		status = 500
	}
	return &Error{Code: code, HTTPStatus: status, Message: msg, Cause: cause}
}

// From 把任意 error 归一为 *Error；未知错误一律 500，且不泄露内部细节。
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		return ae
	}
	return &Error{Code: CodeInternal, HTTPStatus: 500, Message: "内部错误", Cause: err}
}

var (
	ErrNotFound     = New(CodeNotFound, "资源不存在", nil)
	ErrConflict     = New(CodeConflict, "资源冲突", nil)
	ErrTooLarge     = New(CodeTooLarge, "请求过大", nil)
	ErrUnauthorized = New(CodeUnauthorized, "未授权", nil)
	ErrBadRequest   = New(CodeBadRequest, "参数不合法", nil)
	ErrTimeout      = New(CodeTimeout, "请求超时", nil)
)
