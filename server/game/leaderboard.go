package game

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

type leaderboardDirectory interface {
	LeaderboardEntries(context.Context) ([]sporenet.LeaderboardEntry, error)
}

func (e *API) writeLeaderboard(writer http.ResponseWriter, req *http.Request, currentUser *sporenet.User, query url.Values) {
	isFriendsBoard := strings.EqualFold(query.Get("varient"), "friends")
	if isFriendsBoard && currentUser == nil {
		writeXML(writer, http.StatusOK, leaderboardResponse(nil, query, 0))
		return
	}
	directory, isSupported := e.userManager.(leaderboardDirectory)
	if !isSupported {
		writeXML(writer, http.StatusOK, xmlResponse(false))
		return
	}
	entries, err := directory.LeaderboardEntries(req.Context())
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("leaderboard profile read failed: %v", err)
		}
		writeXML(writer, http.StatusOK, xmlResponse(false))
		return
	}
	if isFriendsBoard {
		view := currentUser.View()
		friends := view.Associations[sporenet.FriendAssociationList]
		friendIDs := make(map[int64]struct{}, len(friends))
		for _, friend := range friends {
			if friend.ID > 0 && friend.ID != view.Account.ID {
				friendIDs[friend.ID] = struct{}{}
			}
		}
		friendEntries := make([]sporenet.LeaderboardEntry, 0, len(friendIDs))
		for _, entry := range entries {
			if _, isFriend := friendIDs[entry.ID]; isFriend {
				friendEntries = append(friendEntries, entry)
			}
		}
		entries = friendEntries
	}
	centeredUserID := int64(0)
	if currentUser != nil && strings.EqualFold(query.Get("varient"), "centered") {
		centeredUserID = currentUser.Account.ID
	}
	writeXML(writer, http.StatusOK, leaderboardResponse(entries, query, centeredUserID))
}

func leaderboardResponse(players []sporenet.LeaderboardEntry, query url.Values, centeredUserID int64) string {
	sortLeaderboardPlayers(players, query.Get("name"))
	start := leaderboardNonNegativeInt(query.Get("start"), 0)
	count := leaderboardNonNegativeInt(query.Get("count"), 15)
	if count == 0 {
		count = 15
	}
	if start > len(players) {
		start = len(players)
	}
	if centeredUserID > 0 {
		center := slices.IndexFunc(players, func(entry sporenet.LeaderboardEntry) bool { return entry.ID == centeredUserID })
		if center >= 0 {
			// Build 103 pages with the requested start. In centered mode it is
			// an offset from the first window around the authenticated player.
			centeredStart := min(max(0, center-count/2), max(0, len(players)-count))
			start += min(centeredStart, len(players)-start)
		}
	}
	end := start + min(count, len(players)-start)
	players = players[start:end]
	isPVP := strings.HasPrefix(strings.ToLower(query.Get("name")), "pvp_")
	categoryNames := []string{
		"progression", "xp", "totalKills", "deaths", "killDeathRatio", "damageMax", "healingMax",
	}
	if isPVP {
		categoryNames = []string{"wins", "playerKills", "damageMax", "healingMax"}
	}
	categoryNodes := make([]string, 0, len(categoryNames))
	for _, name := range categoryNames {
		categoryNodes = append(categoryNodes, xmlText("category", name))
	}
	playerNodes := make([]string, 0, len(players))
	for _, entry := range players {
		statNode := leaderboardPVEStats(entry)
		if isPVP {
			statNode = leaderboardPVPStats(entry)
		}
		playerNodes = append(playerNodes, xmlNode("player",
			xmlText("id", strconv.FormatInt(entry.ID, 10)),
			xmlText("name", entry.DisplayName), xmlNode("stats", statNode...),
		))
	}
	return xmlResponse(true,
		xmlNode("stats", categoryNodes...),
		xmlNode("players", playerNodes...),
		xmlText("count", strconv.Itoa(len(players))),
	)
}

func leaderboardPVEStats(entry sporenet.LeaderboardEntry) []string {
	stats := entry.Stats
	return []string{
		xmlText("progression", number(leaderboardProgression(entry))),
		xmlText("xp", number(entry.XP)),
		xmlText("totalKills", number(stats.PVETotalKill)),
		xmlText("deaths", number(stats.PVEDeath)),
		xmlText("killDeathRatio", profileKillDeathRatio(stats.PVETotalKill, stats.PVEDeath)),
		xmlText("damageMax", profileWholeStatNumber(stats.PVEDamageMaximum)),
		xmlText("healingMax", profileWholeStatNumber(stats.PVEHealingMaximum)),
	}
}

func leaderboardProgression(entry sporenet.LeaderboardEntry) uint32 {
	// Build 103 reads campaign progression from the upper word and star rank
	// from the lower word before formatting the leaderboard level.
	return entry.ChainProgression<<16 | entry.StarLevel&0xffff
}

func leaderboardPVPStats(entry sporenet.LeaderboardEntry) []string {
	stats := entry.Stats
	return []string{
		xmlText("wins", number(stats.PVPWin)),
		xmlText("playerKills", number(stats.PVPPlayerKill)),
		xmlText("damageMax", profileStatNumber(stats.PVPDamageMaximum)),
		xmlText("healingMax", profileStatNumber(stats.PVPHealingMaximum)),
	}
}

func sortLeaderboardPlayers(players []sporenet.LeaderboardEntry, name string) {
	sort.SliceStable(players, func(leftIndex, rightIndex int) bool {
		left := leaderboardSortNumber(players[leftIndex], name)
		right := leaderboardSortNumber(players[rightIndex], name)
		if left == right {
			leftName := strings.ToLower(players[leftIndex].DisplayName)
			rightName := strings.ToLower(players[rightIndex].DisplayName)
			if leftName == rightName {
				return players[leftIndex].ID < players[rightIndex].ID
			}
			return leftName < rightName
		}
		return left > right
	})
}

func leaderboardSortNumber(entry sporenet.LeaderboardEntry, name string) float64 {
	stats := entry.Stats
	switch name {
	case "progression":
		return float64(leaderboardProgression(entry))
	case "kills":
		return float64(stats.PVETotalKill)
	case "ratio":
		return leaderboardRatio(stats.PVETotalKill, stats.PVEDeath)
	case "damage":
		return stats.PVEDamageMaximum
	case "healing":
		return stats.PVEHealingMaximum
	case "pvp_wins":
		return float64(stats.PVPWin)
	case "pvp_kills":
		return float64(stats.PVPPlayerKill)
	case "pvp_damage":
		return stats.PVPDamageMaximum
	case "pvp_healing":
		return stats.PVPHealingMaximum
	default:
		return float64(entry.XP)
	}
}

func leaderboardRatio(numerator uint64, denominator uint64) float64 {
	if denominator == 0 {
		return float64(numerator)
	}
	return float64(numerator) / float64(denominator)
}

func leaderboardNonNegativeInt(text string, fallback int) int {
	parsed, err := strconv.Atoi(text)
	if err != nil || parsed < 0 {
		return fallback
	}
	return parsed
}
