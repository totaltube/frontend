package site

import "github.com/flosch/pongo2/v6"

// Неизвестное количество не ограничивает ссылку; известный ноль учитывается.
func modelNofollow(total *pongo2.Value, minimum int) bool {
	return minimum > 0 && total != nil && !total.IsNil() && total.Integer() < minimum
}
