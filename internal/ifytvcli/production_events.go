package ifytvcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

type productionEventPage struct {
	Events           []productionEvent `json:"events"`
	NextSeq          uint64            `json:"next_seq,omitempty"`
	SnapshotRequired *bool             `json:"snapshot_required"`
}

type productionEvent struct {
	Seq    uint64          `json:"seq"`
	Type   string          `json:"type"`
	StepID string          `json:"step_id,omitempty"`
	NodeID string          `json:"node_id,omitempty"`
	TaskID string          `json:"task_id,omitempty"`
	Delta  json.RawMessage `json:"delta"`
}

func (c *client) readEpisodeEvents(ctx context.Context, o options) (output, *failure) {
	var result output
	c.addCanvasLocation(&result, o.project, "")
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	p := o.production
	params := url.Values{
		"after_seq": {strconv.FormatUint(p.afterSeq, 10)},
		"limit":     {strconv.Itoa(p.eventLimit)},
	}
	path := productionRunsPath(o.project) + "/" + p.runID + "/events?" + params.Encode()
	var page productionEventPage
	c = c.productionClient()
	if problem := c.json(ctx, http.MethodGet, path, nil, "", true, &page, http.StatusOK); problem != nil {
		return result, c.workflowFailure(&result, problem)
	}
	if page.Events == nil || len(page.Events) > p.eventLimit || page.SnapshotRequired == nil {
		return result, invalidProductionRunReply()
	}
	previous := p.afterSeq
	for _, e := range page.Events {
		if e.Seq <= previous || !validProductionID(e.Type) ||
			(e.StepID != "" && !nodePattern.MatchString(e.StepID)) ||
			(e.NodeID != "" && !nodePattern.MatchString(e.NodeID)) ||
			(e.TaskID != "" && !validUUID(e.TaskID)) || !jsonObject(e.Delta) {
			return result, invalidProductionRunReply()
		}
		previous = e.Seq
	}
	if len(page.Events) != 0 && page.NextSeq != previous {
		return result, invalidProductionRunReply()
	}
	if len(page.Events) == 0 && page.NextSeq != 0 && page.NextSeq < p.afterSeq {
		return result, invalidProductionRunReply()
	}
	result.EpisodeEvents = &page
	return result, nil
}
