package gorequest

import (
	"errors"
	"reflect"
	"strconv"
	"strings"

	validation "github.com/go-ozzo/ozzo-validation/v4"
)

func validationData(err error, value reflect.Value) (any, error) {
	var internal validation.InternalError
	if errors.As(err, &internal) && internal.InternalError() != nil {
		return nil, internal.InternalError()
	}

	var fields validation.Errors
	if !errors.As(err, &fields) {
		return err.Error(), nil
	}
	return fieldErrors(fields, indirect(value))
}

func fieldErrors(fields validation.Errors, value reflect.Value) (any, error) {
	if value.Kind() == reflect.Slice || value.Kind() == reflect.Array {
		items := make([]any, value.Len())
		for key, err := range fields {
			index, parseErr := strconv.Atoi(key)
			if parseErr != nil || index < 0 || index >= len(items) || strconv.Itoa(index) != key {
				// Custom validation errors may attach named details to a collection.
				return objectErrors(fields, value)
			}
			if err == nil {
				continue
			}
			detail, internalErr := validationData(err, value.Index(index))
			if internalErr != nil {
				return nil, internalErr
			}
			items[index] = detail
		}
		return items, nil
	}
	return objectErrors(fields, value)
}

func objectErrors(fields validation.Errors, value reflect.Value) (map[string]any, error) {
	details := make(map[string]any, len(fields))
	for key, err := range fields {
		if err == nil {
			continue
		}
		child, name := jsonField(value, key)
		detail, internalErr := validationData(err, child)
		if internalErr != nil {
			return nil, internalErr
		}
		details[name] = detail
	}
	return details, nil
}

func jsonField(value reflect.Value, key string) (reflect.Value, string) {
	switch value.Kind() {
	case reflect.Struct:
		var fallback reflect.StructField
		var fallbackName string
		for _, field := range reflect.VisibleFields(value.Type()) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				name = field.Name
			}
			if name == key {
				child, _ := value.FieldByIndexErr(field.Index)
				return child, name
			}
			if field.Name == key {
				fallback, fallbackName = field, name
			}
		}
		if fallbackName != "" {
			child, _ := value.FieldByIndexErr(fallback.Index)
			return child, fallbackName
		}
	case reflect.Map:
		return mapValue(value, key), key
	}
	return reflect.Value{}, key
}

func mapValue(value reflect.Value, key string) reflect.Value {
	mapKey := reflect.New(value.Type().Key()).Elem()
	switch mapKey.Kind() {
	case reflect.String:
		mapKey.SetString(key)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(key, 10, mapKey.Type().Bits())
		if err != nil {
			return reflect.Value{}
		}
		mapKey.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(key, 10, mapKey.Type().Bits())
		if err != nil {
			return reflect.Value{}
		}
		mapKey.SetUint(n)
	default:
		return reflect.Value{}
	}
	return value.MapIndex(mapKey)
}

func indirect(value reflect.Value) reflect.Value {
	for value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface {
		value = value.Elem()
	}
	return value
}
