package instance

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInternalErrorKind_String(t *testing.T) {
	tests := []struct {
		kind internalErrorKind
		want string
	}{
		{kindInvariantPanic, "invariant evaluation panic"},
		{kindConstraintPanic, "constraint checking panic"},
		{internalErrorKind(0), "internalErrorKind(0)"},
		{internalErrorKind(999), "internalErrorKind(999)"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.kind.String())
		})
	}
}

func TestInternalError_Error(t *testing.T) {
	t.Run("with cause", func(t *testing.T) {
		err := &internalError{
			Kind:  kindInvariantPanic,
			Cause: errors.New("division by zero"),
		}
		assert.Equal(t, "invariant evaluation panic: division by zero", err.Error())
	})

	t.Run("without cause", func(t *testing.T) {
		err := &internalError{
			Kind: kindConstraintPanic,
		}
		assert.Equal(t, "constraint checking panic", err.Error())
	})

	t.Run("a kind with no name, without cause", func(t *testing.T) {
		err := &internalError{
			Kind: internalErrorKind(999),
		}
		assert.Equal(t, "internalErrorKind(999)", err.Error())
	})
}

func TestInternalError_Unwrap(t *testing.T) {
	cause := errors.New("underlying error")
	err := &internalError{
		Kind:  kindConstraintPanic,
		Cause: cause,
	}
	assert.Equal(t, cause, err.Unwrap())
}

func TestWrapPanicValue_WithError(t *testing.T) {
	var result *internalError

	func() {
		defer func() {
			result = wrapPanicValue(recover(), kindInvariantPanic)
		}()
		panic(errors.New("test error"))
	}()

	require.NotNil(t, result)
	assert.Equal(t, kindInvariantPanic, result.Kind)
	assert.Equal(t, "test error", result.Cause.Error())
	assert.NotEmpty(t, result.Stack, "stack trace should be captured")
}

func TestWrapPanicValue_WithString(t *testing.T) {
	var result *internalError

	func() {
		defer func() {
			result = wrapPanicValue(recover(), kindConstraintPanic)
		}()
		panic("string panic message")
	}()

	require.NotNil(t, result)
	assert.Equal(t, kindConstraintPanic, result.Kind)
	assert.Equal(t, "string panic message", result.Cause.Error())
	assert.NotEmpty(t, result.Stack)
}

func TestWrapPanicValue_WithOtherType(t *testing.T) {
	var result *internalError

	func() {
		defer func() {
			result = wrapPanicValue(recover(), kindConstraintPanic)
		}()
		panic(42)
	}()

	require.NotNil(t, result)
	assert.Equal(t, kindConstraintPanic, result.Kind)
	assert.Equal(t, "panic: 42", result.Cause.Error())
	assert.NotEmpty(t, result.Stack)
}
