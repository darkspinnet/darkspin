package blaze

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/pvp"
)

func matchmakingCriteria(fields []tdf.Field) (pvp.MatchmakingCriteria, error) {
	attributes := fieldValue(fields, "ATTR")
	if attributes.Type != tdf.Map || attributes.KeyType != tdf.String || attributes.ValueType != tdf.String {
		return pvp.MatchmakingCriteria{}, errors.New("matchmaking attributes invalid")
	}
	attributesByName := make(map[string]string, len(attributes.Entries))
	for _, attribute := range attributes.Entries {
		attributesByName[attribute.Key.String] = attribute.Value.String
	}
	rules := fieldValue(fields, "CRIT")
	gameType, err := matchmakingGameType(attributesByName["GameType"], fieldValue(rules.Fields, "RLST"))
	if err != nil {
		return pvp.MatchmakingCriteria{}, fmt.Errorf("criteriaGameType: %w", err)
	}
	isRanked := attributesByName["Ranked"] == "1"
	playerCount := attributesByName["ExpectedPlayerCount"]
	teamSize := attributesByName["TeamSize"]
	gameRule := fieldValue(rules.Fields, "SIZE")
	teamRule := fieldValue(rules.Fields, "TEAM")
	// The installed client still writes native 4/2 SIZE and TEAM rules when
	// Fang rewrites the two queue attributes for the supported Unranked 1v1.
	isUnrankedOneVersusOne := gameType == pvp.ArenaGameType && !isRanked && playerCount == "2" && teamSize == "1"
	expectedPlayerCount, err := matchmakingSize(playerCount, gameRule, isUnrankedOneVersusOne, pvp.ArenaExpectedPlayerCount)
	if err != nil {
		return pvp.MatchmakingCriteria{}, fmt.Errorf("criteriaPlayerCount: %w", err)
	}
	expectedTeamSize, err := matchmakingSize(teamSize, teamRule, isUnrankedOneVersusOne, pvp.ArenaTeamSize)
	if err != nil {
		return pvp.MatchmakingCriteria{}, fmt.Errorf("criteriaTeamSize: %w", err)
	}
	criteria := pvp.MatchmakingCriteria{
		GameType: gameType, ExpectedPlayerCount: expectedPlayerCount, TeamSize: expectedTeamSize,
		SelectedDifficulty: attributesByName["SelectedDifficulty"], IsRanked: isRanked,
	}
	if gameType == pvp.CampaignGameType {
		criteria.IsEarlierMissionAllowed = acceptsEarlierMission(criteria.SelectedDifficulty, fieldValue(rules.Fields, "RLST"))
	}
	return criteria, nil
}

// Build 103 C387A0 sends a cumulative minor list for major searches.
// Missing, inconsistent and exact rules retain the single selected mission.
func acceptsEarlierMission(selection string, rules tdf.Value) bool {
	level, err := strconv.ParseUint(selection, 10, 32)
	if err != nil || level == 0 {
		return false
	}
	minor := int((level-1)%4 + 1)
	if minor == 1 {
		return false
	}
	thresholds := [...]string{"one", "two", "three", "four"}
	isUber, isMajor, isMinor := false, false, false
	for _, rule := range rules.Items {
		threshold := fieldValue(rule.Fields, "THLD").String
		accepted := fieldValue(rule.Fields, "VALU")
		switch fieldValue(rule.Fields, "NAME").String {
		case "DarksporeUberThreatLevelRule", "DarksporeMajorThreatLevelRule":
			if threshold != "requireExactMatch" || accepted.Type != tdf.List ||
				len(accepted.Items) != 1 || accepted.Items[0].Type != tdf.String {
				return false
			}
			if fieldValue(rule.Fields, "NAME").String == "DarksporeUberThreatLevelRule" {
				isUber = accepted.Items[0].String == strconv.FormatUint((level-1)/40, 10)
			} else {
				isMajor = accepted.Items[0].String == strconv.FormatUint((level-1)/4%10+1, 10)
			}
		case "DarksporeMinorThreatLevelRule":
			if threshold != thresholds[minor-1] || accepted.Type != tdf.List || len(accepted.Items) != minor {
				return false
			}
			for index, item := range accepted.Items {
				if item.Type != tdf.String || item.String != strconv.Itoa(index+1) {
					return false
				}
			}
			isMinor = true
		}
	}
	return isUber && isMajor && isMinor
}

func matchmakingGameType(attribute string, rules tdf.Value) (uint32, error) {
	gameType, err := matchmakingNumber(attribute, 32)
	if err != nil {
		return 0, fmt.Errorf("attributeGameType: %w", err)
	}
	for _, rule := range rules.Items {
		if fieldValue(rule.Fields, "NAME").String != "DarksporeGameTypeRule" ||
			fieldValue(rule.Fields, "THLD").String != "requireExactMatch" {
			continue
		}
		accepted := fieldValue(rule.Fields, "VALU")
		if accepted.Type != tdf.List || len(accepted.Items) != 1 || accepted.Items[0].Type != tdf.String {
			return 0, errors.New("exact game type must specify one value")
		}
		acceptedType, err := strconv.ParseUint(accepted.Items[0].String, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("exactGameType: %w", err)
		}
		if gameType != 0 && gameType != acceptedType {
			return 0, errors.New("exact game type conflicts with game type attribute")
		}
		gameType = acceptedType
	}
	return uint32(gameType), nil
}

func matchmakingSize(attribute string, rule tdf.Value, isSizeOverridden bool, nativeSize uint16) (uint16, error) {
	size, err := matchmakingNumber(attribute, 16)
	if err != nil {
		return 0, fmt.Errorf("attributeSize: %w", err)
	}
	threshold := fieldValue(rule.Fields, "THLD").String
	if threshold != "requireExactMatch" && threshold != "thirtySecondDecay" {
		return uint16(size), nil
	}
	labels := []string{"PCNT", "PCAP"}
	if threshold == "requireExactMatch" {
		labels = append(labels, "PMIN")
	}
	var ruleSize uint64
	for _, label := range labels {
		field, isFound := tdf.Find(rule.Fields, label)
		if !isFound {
			continue
		}
		if field.Type != tdf.Integer || field.Integer < 1 || field.Integer > 0xffff {
			return 0, fmt.Errorf("invalid rule size %s", label)
		}
		if ruleSize != 0 && ruleSize != field.Integer {
			return 0, fmt.Errorf("rule size %s conflicts with the rest of the rule", label)
		}
		ruleSize = field.Integer
	}
	if size == 0 {
		return uint16(ruleSize), nil
	}
	if ruleSize != 0 && size != ruleSize && !(isSizeOverridden && ruleSize == uint64(nativeSize)) {
		return 0, errors.New("rule size conflicts with size attribute")
	}
	return uint16(size), nil
}

func matchmakingNumber(attribute string, bits int) (uint64, error) {
	if attribute == "" {
		return 0, nil
	}
	number, err := strconv.ParseUint(attribute, 10, bits)
	if err != nil {
		return 0, fmt.Errorf("attributeNumber: %w", err)
	}
	return number, nil
}
