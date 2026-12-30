package fastcopier

import (
	"errors"
	"fmt"
	"reflect"
)

// Sentinel errors returned by Copy.
var (
	// ErrTypeInvalid is returned when the type of an input variable does not meet requirements.
	ErrTypeInvalid = errors.New("invalid type")
	// ErrTypeNonCopyable is returned when copying between the given types is not supported.
	ErrTypeNonCopyable = errors.New("type is not copyable")
	// ErrValueInvalid is returned when an input value does not meet requirements.
	ErrValueInvalid = errors.New("invalid value")
	// ErrFieldRequireCopying is returned when a required field has no matching counterpart.
	ErrFieldRequireCopying = errors.New("field requires copying")
	// ErrCircularReference is returned when a pointer cycle is detected during copying.
	ErrCircularReference = errors.New("circular reference detected")
)

// CopyError carries the types and field path of a failed copy and wraps a sentinel error, so errors.Is still works.
type CopyError struct {
	// SrcType is the fully-qualified type name of the source value involved in the failure.
	SrcType string
	// DstType is the fully-qualified type name of the destination value involved in the failure.
	DstType string
	// SrcField is the dotted source field path from SrcType (e.g. "Items.Leaf.Note"), or empty for top-level errors.
	SrcField string
	// DstField is the dotted destination field path from DstType, or empty for top-level errors.
	DstField string
	// SrcFieldType is the type of the value at the end of SrcField, its run-time type inside an interface, or SrcType without a path.
	SrcFieldType string
	// DstFieldType is the type of the value at the end of DstField, or DstType without a path.
	DstFieldType string
	// Err is the underlying sentinel error (e.g. ErrTypeNonCopyable).
	Err error
}

func (e *CopyError) Error() string {
	if e.SrcField != "" || e.DstField != "" {
		field := e.SrcField
		if field == "" {
			field = e.DstField
		}
		if e.SrcFieldType != "" && e.DstFieldType != "" {
			return fmt.Sprintf("%v: %v -> %v (field %q: %v -> %v)", e.Err, e.SrcType, e.DstType, field, e.SrcFieldType, e.DstFieldType)
		}
		return fmt.Sprintf("%v: %v -> %v (field %q)", e.Err, e.SrcType, e.DstType, field)
	}
	return fmt.Sprintf("%v: %v -> %v", e.Err, e.SrcType, e.DstType)
}

// Unwrap returns the underlying sentinel error so errors.Is works transparently.
func (e *CopyError) Unwrap() error { return e.Err }

// newCopyError constructs a CopyError for a type-level failure (no field context).
func newCopyError(err error, srcType, dstType reflect.Type) *CopyError {
	e := newFieldCopyError(err, srcType, dstType, "", "")
	e.SrcFieldType, e.DstFieldType = e.SrcType, e.DstType
	return e
}

// newFieldCopyError constructs a CopyError with field-level context.
func newFieldCopyError(err error, srcType, dstType reflect.Type, srcField, dstField string) *CopyError {
	return &CopyError{Err: err, SrcType: srcType.String(), DstType: dstType.String(), SrcField: srcField, DstField: dstField}
}

// fieldError returns a new error for err at a field pair of two enclosing types, ahead of any path err already has.
func fieldError(err error, src, dst pathStep) *CopyError {
	ce, ok := errors.AsType[*CopyError](err)
	if !ok {
		ce = newCopyError(err, src.fieldType, dst.fieldType)
	}
	e := newFieldCopyError(ce.Err, src.in, dst.in, joinPath(src.field, ce.SrcField), joinPath(dst.field, ce.DstField))
	e.SrcFieldType, e.DstFieldType = ce.SrcFieldType, ce.DstFieldType
	return e
}

// pathStep is one side of a field pair: a field or map key, its type and the type that holds it.
type pathStep struct {
	in        reflect.Type
	field     string
	fieldType reflect.Type
}

func stepOf(in reflect.Type, f reflect.StructField) pathStep { return pathStep{in, f.Name, f.Type} }

func joinPath(field, rest string) string {
	if rest == "" {
		return field
	}
	return field + "." + rest
}

// own marks a CopyError as the engine's, so enclosing fields may extend its path; a copier's error is never marked.
func (ctx *copyCtx) own(err error) error {
	if ce, ok := err.(*CopyError); ok { //nolint:errorlint // a wrapped error is passed through as it is
		ctx.pathErr = ce
	}
	return err
}

// owns reports whether err is the error last marked by own.
func (ctx *copyCtx) owns(err error) bool {
	ce, ok := err.(*CopyError) //nolint:errorlint // only the marked value itself
	return ok && ce == ctx.pathErr
}

// atField adds the field pair to the path of an engine error met during a copy.
func (ctx *copyCtx) atField(err error, dst, src reflect.Value, fp *fieldPlan) error {
	if !ctx.owns(err) {
		return err
	}
	dstType, srcType := dst.Type(), src.Type()
	return ctx.own(fieldError(err, stepOf(srcType, srcType.FieldByIndex(fp.srcIndex)), stepOf(dstType, dstType.FieldByIndex(fp.dstIndex))))
}

// newRequiredFieldError reports that a field tagged required cannot be copied.
func newRequiredFieldError(structType reflect.Type, field string) error {
	return fmt.Errorf("%w: struct field '%v[%s]' requires copying", ErrFieldRequireCopying, structType, field)
}
