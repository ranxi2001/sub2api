package service

import "context"

type supplierActorKey struct{}

func WithSupplierActor(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, supplierActorKey{}, id)
}

func SupplierActor(ctx context.Context) int64 {
	id, _ := ctx.Value(supplierActorKey{}).(int64)
	return id
}
