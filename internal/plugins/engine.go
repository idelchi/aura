package plugins

import (
	"context"
	"fmt"
	"go/types"
	"reflect"
)

// bind supplies a typed wrapper after validating the VM's export signature.
func bind[T any](p *Plugin, name string) (T, error) {
	var zero T
	value, err := p.function(name, reflect.TypeFor[T]())
	if err != nil {
		return zero, err
	}
	return value.Interface().(T), nil
}

// function binds an exported VM function to the typed contract used by Aura.
func (p *Plugin) function(name string, signature reflect.Type) (reflect.Value, error) {
	f := p.engine.Pkg.Func(name)
	if f == nil {
		return reflect.Value{}, fmt.Errorf("no exported function %s", name)
	}
	if !matchesType(f.Signature, signature) {
		return reflect.Value{}, fmt.Errorf("%s has signature %s, expected %s", name, f.Signature, signature)
	}
	return reflect.MakeFunc(signature, func(values []reflect.Value) []reflect.Value {
		args := make([]any, len(values))
		ctx := context.Background()
		for i, v := range values {
			args[i] = v.Interface()
		}
		if len(args) > 0 {
			if c, ok := args[0].(context.Context); ok {
				ctx = c
			}
		}
		objects, err := p.engine.Call(ctx, name, args...)
		out := make([]reflect.Value, signature.NumOut())
		for i := range out {
			out[i] = reflect.Zero(signature.Out(i))
		}
		if err == nil {
			for i, o := range objects {
				value, e := o.Interface()
				if e != nil {
					err = e
					break
				}
				if value != nil {
					out[i] = reflect.ValueOf(value)
				}
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				err = &pluginPanic{value: err}
			}
			if len(out) > 0 && signature.Out(len(out)-1) == reflect.TypeFor[error]() {
				out[len(out)-1] = reflect.ValueOf(err)
			} else {
				panic(err)
			}
		}
		return out
	}), nil
}

// matchesType compares only the Go types crossing the plugin call boundary.
func matchesType(source types.Type, target reflect.Type) bool {
	source = types.Unalias(source)
	if named, ok := source.(*types.Named); ok {
		path := ""
		if named.Obj().Pkg() != nil {
			path = named.Obj().Pkg().Path()
		}
		return path == target.PkgPath() && named.Obj().Name() == target.Name()
	}
	switch source := source.(type) {
	case *types.Basic:
		return source.Name() == target.String()
	case *types.Interface:
		return source.NumMethods() == 0 && target.Kind() == reflect.Interface && target.NumMethod() == 0
	case *types.Pointer:
		return target.Kind() == reflect.Pointer && matchesType(source.Elem(), target.Elem())
	case *types.Slice:
		return target.Kind() == reflect.Slice && matchesType(source.Elem(), target.Elem())
	case *types.Map:
		return target.Kind() == reflect.Map && matchesType(source.Key(), target.Key()) && matchesType(source.Elem(), target.Elem())
	case *types.Signature:
		if target.Kind() != reflect.Func || source.Variadic() != target.IsVariadic() || source.Params().Len() != target.NumIn() || source.Results().Len() != target.NumOut() {
			return false
		}
		for i := range target.NumIn() {
			if !matchesType(source.Params().At(i).Type(), target.In(i)) {
				return false
			}
		}
		for i := range target.NumOut() {
			if !matchesType(source.Results().At(i).Type(), target.Out(i)) {
				return false
			}
		}
		return true
	}
	return false
}
