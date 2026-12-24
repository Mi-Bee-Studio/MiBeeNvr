package httpx

import (
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
)

// FilterByCameraScope keeps only rows whose camera ID is allowed by the
// authenticated principal's camera/group whitelist (#63). It returns the
// filtered slice and the scoped count (>=0), or the original slice and -1
// when the principal is unrestricted.
func FilterByCameraScope[T any](r *http.Request, rows []T, cameraID func(T) string) ([]T, int) {
	id, ok := middleware.IdentityFrom(r.Context())
	if !ok || (len(id.Cameras) == 0 && len(id.Groups) == 0) {
		return rows, -1
	}
	out := make([]T, 0, len(rows))
	for _, row := range rows {
		if id.CameraAllowed(cameraID(row)) {
			out = append(out, row)
		}
	}
	return out, len(out)
}
