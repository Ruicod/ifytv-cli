package ifytvcli

import (
	"context"
	"encoding/json"
	"net/http"
)

type canvasModelCatalog struct {
	Source   string               `json:"source"`
	Channels []canvasModelChannel `json:"channels"`
}

type canvasModelChannel struct {
	ID         string        `json:"id"`
	Capability string        `json:"capability"`
	Models     []canvasModel `json:"models"`
}

type canvasModel struct {
	Model       string          `json:"model"`
	DisplayName string          `json:"display_name"`
	Params      json.RawMessage `json:"params"`
}

func (c *client) canvasModels(ctx context.Context) (*canvasModelCatalog, *failure) {
	var published struct {
		Channels []canvasModelChannel `json:"channels"`
	}
	if problem := c.productionClient().json(ctx, http.MethodGet, "/api/v1/canvas/channels", nil, "", false, &published, http.StatusOK); problem != nil {
		return nil, problem
	}
	invalid := fail("invalid_catalog", "The site returned an invalid canvas model catalog.")
	if published.Channels == nil {
		return nil, invalid
	}
	for _, channel := range published.Channels {
		if !validProductionID(channel.ID) || !validProductionID(channel.Capability) || channel.Models == nil {
			return nil, invalid
		}
		for _, model := range channel.Models {
			if !validProductionID(model.Model) {
				return nil, invalid
			}
		}
	}
	return &canvasModelCatalog{Source: "site_publication", Channels: published.Channels}, nil
}
