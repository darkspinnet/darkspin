package game

import "github.com/darkspinnet/darkspin/server/sporenet"

// Build-103 9E2020 multiplies the hero's authored ClassAttributes cap by
// 9CEA60's purchased genetic-upgrade scale. A zero cap disables that limit.
// This is the equipment baseline; temporary combat modifiers apply afterward.
func limitHeroStat(amount float32, template *sporenet.TemplateCreature, name string, unlockRank uint32) float32 {
	amount = max(float32(0), amount)
	classLimit := classHeroStatLimit(template, name)
	if classLimit <= 0 {
		return amount
	}
	scale := float32(1)
	if uint64(unlockRank) < uint64(len(template.StatCapScales)) {
		scale = template.StatCapScales[unlockRank]
	}
	return min(amount, classLimit*scale)
}

func classHeroStatLimit(template *sporenet.TemplateCreature, name string) float32 {
	if template == nil {
		return 0
	}
	index := -1
	switch name {
	case "STR":
		index = 0
	case "DEX":
		index = 1
	case "MIND":
		index = 2
	case "HLTH":
		index = 3
	case "MANA":
		index = 4
	case "PDEF":
		index = 5
	case "EDEF":
		index = 6
	case "CRTR":
		index = 7
	}
	if index < 0 {
		return 0
	}
	return template.StatCaps[index]
}

func limitArenaHeroStat(amount float32, template *sporenet.TemplateCreature, name string) float32 {
	// Build 103 9E2800 applies the account-rank limit before this Arena
	// projection. 9E2330 transforms the class limit in the same health units.
	bonus := float32(0)
	if name == "HLTH" {
		bonus = 1000 // LabsTuning 0xAFA405AA, with multiplier 0x6CC66A1F = 1.
	}
	amount += bonus
	classLimit := classHeroStatLimit(template, name)
	if classLimit <= 0 {
		return amount
	}
	return min(amount, classLimit*5+bonus) // LabsTuning 0x0F3AF2AB.
}

func cappedHeroStats(stats []sporenet.Stat, template *sporenet.TemplateCreature, unlockRank uint32) []sporenet.Stat {
	cappedStats := append([]sporenet.Stat(nil), stats...)
	for index := range cappedStats {
		stat := &cappedStats[index]
		base := limitHeroStat(float32(stat.Maximum), template, stat.Name, unlockRank)
		total := limitHeroStat(float32(stat.Maximum)+float32(stat.Current), template, stat.Name, unlockRank)
		stat.Maximum = uint32(base)
		stat.Current = uint32(max(float32(0), total-base))
	}
	return cappedStats
}
