package server

import "github.com/OCM-digital/sprintless/internal/model"

// The pipelines in these tests are bare: only what a test puts in a gate is
// asked of a change there.
func init() { model.FromZeroForAll = false }
