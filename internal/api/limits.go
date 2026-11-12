package api

import (
	"github.com/dropshelf/dropshelf/internal/limits"
)

// limitDefaults is the instance's defaults for limits.For, read off the instance representation so
// the API and the drop host start from the same numbers. A capability that is off contributes zero.
func (h *handlers) limitDefaults() limits.Defaults {
	var d limits.Defaults
	if fl := h.Instance.Platform.Assets.Limits; fl != nil {
		d.MaxAssetSize, d.MaxAssetBytes = fl.MaxFileBytes, fl.MaxBytesPerDrop
	}
	if db := h.Instance.Platform.DB.Limits; db != nil {
		d.MaxDocBytes = db.MaxBytesPerDrop
	}
	return d
}
