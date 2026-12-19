package auth

import "context"

type userIDContextKey struct{}

// ContextWithUserID stores the authenticated user ID in ctx.
func ContextWithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userIDContextKey{}, userID)
}

// GetUserID extracts the authenticated user ID from ctx.
func GetUserID(ctx context.Context) (string, bool) {
	str, ok := ctx.Value(userIDContextKey{}).(string)
	if !ok {
		return "", false
	}
	return str, true
}
