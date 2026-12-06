//go:build scenario

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/scenario"
)

type debugWorldRecipeRequest struct {
	ClientID                      string  `json:"client_id"`
	RunSeed                       *uint64 `json:"run_seed,omitempty"`
	RunSeedHex                    *string `json:"run_seed_hex,omitempty"`
	PopulationSeed                *uint32 `json:"population_seed,omitempty"`
	IsAmbientPopulationSuppressed bool    `json:"is_ambient_population_suppressed"`
}

type debugWorldRecipe struct {
	ClientID                      string  `json:"client_id"`
	InstanceID                    string  `json:"instance_id"`
	PID                           uint32  `json:"pid"`
	UserID                        int64   `json:"user_id"`
	RunSeed                       uint64  `json:"run_seed"`
	RunSeedHex                    string  `json:"run_seed_hex"`
	PopulationSeed                *uint32 `json:"population_seed,omitempty"`
	IsAmbientPopulationSuppressed bool    `json:"is_ambient_population_suppressed"`
	Source                        string  `json:"source"`
}

func configureDebugWorld(ctx context.Context, host *debugHost, clientManager *debugClientManager, payload json.RawMessage) (debugWorldRecipe, error) {
	result := debugWorldRecipe{Source: "server_focused_recipe"}
	var req debugWorldRecipeRequest
	err := decodeDebugPayload(payload, &req)
	if err != nil {
		return result, fmt.Errorf("recipeRequest: %w", err)
	}
	runSeed, err := debugWorldRunSeed(req)
	if err != nil {
		return result, fmt.Errorf("recipeSeed: %w", err)
	}
	owner, err := observeDebugWorldOwner(ctx, host, clientManager, req.ClientID)
	if err != nil {
		return result, fmt.Errorf("recipeOwner: %w", err)
	}
	if owner.profile.GameID != 0 || owner.profile.IsGameplayActive {
		return result, errors.New("configure a focused recipe after accepted login and before mission admission")
	}
	result.ClientID = owner.client.ClientID
	result.InstanceID = owner.client.InstanceID
	result.PID = owner.client.ProcessID
	result.UserID = owner.client.UserID
	err = recheckDebugWorldOwner(ctx, host, clientManager, owner)
	if err != nil {
		return result, fmt.Errorf("recipePrecheck: %w", err)
	}
	recipeRequest := scenario.FocusedRecipeRequest{RunID: host.runID, UserID: owner.client.UserID,
		RunSeed: runSeed, IsAmbientPopulationSuppressed: req.IsAmbientPopulationSuppressed}
	if req.PopulationSeed != nil {
		recipeRequest.PopulationSeed = *req.PopulationSeed
		recipeRequest.IsPopulationSeedSet = true
	}
	recipe, err := host.server.DebugConfigureRecipe(ctx, recipeRequest)
	if err != nil {
		return result, fmt.Errorf("recipeConfigure: %w", err)
	}
	result.RunSeed = recipe.RunSeed
	result.RunSeedHex = fmt.Sprintf("0x%016x", recipe.RunSeed)
	if recipe.IsPopulationSeedSet {
		populationSeed := recipe.PopulationSeed
		result.PopulationSeed = &populationSeed
	}
	result.IsAmbientPopulationSuppressed = recipe.IsAmbientPopulationSuppressed
	err = recheckDebugWorldOwner(ctx, host, clientManager, owner)
	if err != nil {
		return result, fmt.Errorf("recipePostcheck: %w", err)
	}
	return result, nil
}

func debugWorldRunSeed(req debugWorldRecipeRequest) (uint64, error) {
	if req.RunSeed != nil && req.RunSeedHex != nil {
		return 0, errors.New("provide exactly one of run_seed or run_seed_hex")
	}
	if req.RunSeed != nil {
		if *req.RunSeed == 0 || *req.RunSeed > 9007199254740991 {
			return 0, errors.New("run seed must be a positive exactly representable Lua integer")
		}
		return *req.RunSeed, nil
	}
	if req.RunSeedHex == nil {
		return 0, errors.New("provide exactly one of run_seed or run_seed_hex")
	}
	seedHex := *req.RunSeedHex
	if strings.HasPrefix(seedHex, "0x") || strings.HasPrefix(seedHex, "0X") {
		seedHex = seedHex[2:]
	}
	if len(seedHex) < 1 || len(seedHex) > 16 {
		return 0, errors.New("run_seed_hex requires one to sixteen hexadecimal digits with an optional 0x prefix")
	}
	for _, digit := range seedHex {
		if !(digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f' || digit >= 'A' && digit <= 'F') {
			return 0, errors.New("run_seed_hex contains a non-hexadecimal digit")
		}
	}
	runSeed, err := strconv.ParseUint(seedHex, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("seedHexParse: %w", err)
	}
	if runSeed == 0 {
		return 0, errors.New("run_seed_hex must be nonzero")
	}
	return runSeed, nil
}
