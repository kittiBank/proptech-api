package httpx

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
)

// validate is safe for concurrent use and caches struct metadata.
var validate = newValidator()

func newValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	// Report fields by their JSON name, so error keys match what the FE sent.
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			return ""
		}
		if name == "" {
			return f.Name
		}
		return name
	})
	return v
}

// Decode reads one JSON object from the body into dst, then validates its `validate` tags.
// Unknown fields are ignored. Errors are *apperr.Error: 400 malformed, 413 too large, 422 invalid fields.
func Decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return apperr.PayloadTooLarge()
		}
		return apperr.BadRequest("ส่งข้อมูล JSON ได้เพียงหนึ่งชุด")
	}
	return Validate(dst)
}

// DecodeOptional is Decode for endpoints whose body may be left out: an empty body keeps dst as it is.
func DecodeOptional(r *http.Request, dst any) error {
	br := bufio.NewReader(r.Body)
	if _, err := br.Peek(1); errors.Is(err, io.EOF) {
		return Validate(dst)
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{br, r.Body}
	return Decode(r, dst)
}

// decodeError maps a json.Decoder error to an apperr.
func decodeError(err error) error {
	var (
		maxErr  *http.MaxBytesError
		typeErr *json.UnmarshalTypeError
		syntax  *json.SyntaxError
	)
	switch {
	case errors.Is(err, io.EOF):
		return apperr.BadRequest("ไม่พบข้อมูลในคำขอ")
	case errors.As(err, &maxErr):
		return apperr.PayloadTooLarge()
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return apperr.Validation(map[string]string{typeErr.Field: "ชนิดข้อมูลไม่ถูกต้อง"})
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &typeErr):
		return apperr.BadRequest("รูปแบบ JSON ไม่ถูกต้อง")
	default:
		return apperr.BadRequest("อ่านข้อมูลในคำขอไม่ได้")
	}
}

// Validate checks v's `validate` tags (go-playground/validator). Use it for query structs too.
// It returns apperr.Validation with Thai messages keyed by JSON field path, e.g. "address.city", "photos[1].url".
func Validate(v any) error {
	err := validate.Struct(v)
	if err == nil {
		return nil
	}
	var verrs validator.ValidationErrors
	if !errors.As(err, &verrs) {
		return fmt.Errorf("validate %T: %w", v, err)
	}
	fields := make(map[string]string, len(verrs))
	for _, fe := range verrs {
		fields[fieldPath(fe)] = message(fe)
	}
	return apperr.Validation(fields)
}

// fieldPath drops the root struct name: "createReq.address.city" → "address.city".
func fieldPath(fe validator.FieldError) string {
	ns := fe.Namespace()
	if _, rest, ok := strings.Cut(ns, "."); ok {
		return rest
	}
	return ns
}

// message returns a Thai message for one failed rule.
func message(fe validator.FieldError) string {
	p := fe.Param()
	kind := fe.Kind()
	isText := kind == reflect.String
	isList := kind == reflect.Slice || kind == reflect.Array || kind == reflect.Map

	switch fe.Tag() {
	case "required", "required_if", "required_unless", "required_with", "required_without":
		return "กรุณากรอกข้อมูล"
	case "max", "lte":
		switch {
		case isText:
			return "ต้องไม่เกิน " + p + " ตัวอักษร"
		case isList:
			return "ต้องไม่เกิน " + p + " รายการ"
		}
		return "ต้องไม่เกิน " + p
	case "min", "gte":
		switch {
		case isText:
			return "ต้องมีอย่างน้อย " + p + " ตัวอักษร"
		case isList:
			return "ต้องมีอย่างน้อย " + p + " รายการ"
		}
		return "ต้องไม่น้อยกว่า " + p
	case "len":
		if isList {
			return "ต้องมี " + p + " รายการ"
		}
		return "ต้องมี " + p + " ตัวอักษร"
	case "gt":
		return "ต้องมากกว่า " + p
	case "lt":
		return "ต้องน้อยกว่า " + p
	case "email":
		return "อีเมลไม่ถูกต้อง"
	case "url", "http_url":
		return "ลิงก์ไม่ถูกต้อง"
	case "e164":
		return "เบอร์โทรไม่ถูกต้อง"
	case "uuid", "uuid4", "uuid7":
		return "รหัสอ้างอิงไม่ถูกต้อง"
	case "oneof":
		return "ค่าที่เลือกไม่ถูกต้อง"
	}
	return "ข้อมูลไม่ถูกต้อง"
}
