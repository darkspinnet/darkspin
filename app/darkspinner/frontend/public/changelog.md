# Changelog

### 2026-12-24

- Added six strands of holiday lights behind the heroes in the Arsenal.

### 2026-12-23

- [#279](https://github.com/darkspinnet/darkspin/issues/279) Clear lingering movement when switching campaign heroes to prevent the arriving hero from drifting above the ground.
- [#277](https://github.com/darkspinnet/darkspin/issues/277) Warn before launching when a long Windows installation path could cause hero editor crashes, with an option to remember the choice for that folder.
- [#276](https://github.com/darkspinnet/darkspin/issues/276) Give waiting player commands priority over repeated world polls to reduce combat lag, and keep NPC strafing movements valid when a facing target is unavailable.

### 2026-12-22

- [#274](https://github.com/darkspinnet/darkspin/issues/274) Keep Arcturus missiles and laser markers from consuming enemy and loot IDs, position turret beams before showing them, and remove Arcturus when his death animation ends.
- [#274](https://github.com/darkspinnet/darkspin/issues/274) Clear held attacks on Scarab daze, accept attack releases while dazed, and let a new basic attack interrupt Reconstruct.
- [#274](https://github.com/darkspinnet/darkspin/issues/274) Keep defeated heroes in place during hero selection and let wandering enemies notice stationary heroes.
- [#274](https://github.com/darkspinnet/darkspin/issues/274) Apply elite and captain size increases after spawning at the map's original scale to reduce position mismatches.

### 2026-12-20

- [#272](https://github.com/darkspinnet/darkspin/issues/272) Restore captain model scale to 1.4× and increase elite model scale to 1.3× at spawn and on Mutation Agent promotion.
- [#272](https://github.com/darkspinnet/darkspin/issues/272) Send walking speed and facing for fixed-point retreats to reduce Tanglid snapping, and include elite and captain scale details in diagnostic snapshots.
- [#273](https://github.com/darkspinnet/darkspin/issues/273) Wait for every human player to confirm a co-op squad before starting early, and include the only available third hero when the starter squad's last slot was never saved.
- [#273](https://github.com/darkspinnet/darkspin/issues/273) Let returning co-op players load with their teammates' retained squad records while those teammates are still disconnected.
- [#273](https://github.com/darkspinnet/darkspin/issues/273) Clear stale party membership when a player leaves a running co-op mission for the ship.
- [#271](https://github.com/darkspinnet/darkspin/issues/271) Restore direct Destructor entrances without opening hordes or reinforcements and keep minions in the majority in captain waves when available.
- [#271](https://github.com/darkspinnet/darkspin/issues/271) Fix Tork's Sprout failing at the edge of its effective range.
- [#271](https://github.com/darkspinnet/darkspin/issues/271) Prevent stale movement stops from interrupting the Healing Sprite as it follows its owner.
- [#270](https://github.com/darkspinnet/darkspin/issues/270) Remove Acid Shell's poison cloud immediately on death.
- [#270](https://github.com/darkspinnet/darkspin/issues/270) Limit Laser Tank beam visuals and damage to the same obstacle-clipped endpoint.
- [#270](https://github.com/darkspinnet/darkspin/issues/270) Let terrified enemies flee around obstacles and retry when they cannot find a reachable destination.

### 2026-12-19

- Boss encounters now start with three to five waves based on party size, including bots, followed by the boss and one guaranteed reinforcement wave.
- [#269](https://github.com/darkspinnet/darkspin/issues/269) Avoid minions from each party member's previous replay when a randomized roster slot has another eligible choice.
- Campaign kills award each player 20% more XP per additional human and 10% more per bot, multiplied by personal equipment bonuses.
- Campaign missions draw four random objectives alongside the crystal objective and keep the same goals after a checkpoint reload.
- Health and power capsules restore the collector’s squad and allies within 20 units of the capsule.
- Copies of the same Detail design share one Hero Editor slot.
- Excess mission and cash-out equipment sells automatically for DNA and stays available for vendor buyback for two hours.
- New accounts start with two-planet chains. Ship Engine upgrades unlock three, four and then unlimited planets, with co-op limited by the lowest human engine tier.
- Fallen heroes cannot provide squad abilities until revived.
- Starting at difficulty 7, co-op groups have a 10% chance per eligible special slot to encounter a planet-specific Operative, with limits based on surviving squads.

### 2026-12-18

- [#268](https://github.com/darkspinnet/darkspin/issues/268) Let Tanglids finish their four-second animation after Entangle lands and prevent unnecessary stops between consecutive enemy retreats.
- [#267](https://github.com/darkspinnet/darkspin/issues/267) Prevent a blocked enemy strafe from disconnecting gameplay and freezing combat and hero switching.
- [#267](https://github.com/darkspinnet/darkspin/issues/267) Let Seraph-XS's Trapper Grenade bounce forward above walkable ground during its fuse and move the blast with it.
- [#266](https://github.com/darkspinnet/darkspin/issues/266) End each Auto Turret laser burst after 250 ms so consecutive shots appear separately.
- [#266](https://github.com/darkspinnet/darkspin/issues/266) Charge Arc Weld only after its primary target passes the campaign hit check and prevent chain hits if the cast fails.
- [#266](https://github.com/darkspinnet/darkspin/issues/266) Settle Seraph-XS's Trapper Grenade at its landing point during the fuse so it stays at the blast location.
- [#265](https://github.com/darkspinnet/darkspin/issues/265) Let enemies pick another target or return home when a Healing Sprite expires.
- [#265](https://github.com/darkspinnet/darkspin/issues/265) Keep Viper's poison ticking through rapid hits, apply stacks to base damage only, and let Expunge clear poison after its last tick.

### 2026-12-17

- [#264](https://github.com/darkspinnet/darkspin/issues/264) Keep destroyed Verdanth Ancient Totems solid across reconnects and place catalyst drops clear of the wreckage.
- [#264](https://github.com/darkspinnet/darkspin/issues/264) Keep Charged Strike pursuing until the target is within melee reach so an early retry no longer wastes the strike and its Taunt.
- [#264](https://github.com/darkspinnet/darkspin/issues/264) Reduce Darting Slasher snapping by matching waypoint travel to observed walking speed and avoiding forced position resets between wander steps.

### 2026-12-16

- [#263](https://github.com/darkspinnet/darkspin/issues/263) Keep Nashira and Arachno Terror chasing when they switch to melee so they no longer snap back during the approach.
- [#263](https://github.com/darkspinnet/darkspin/issues/263) Time Webbed Lightning impacts and Shock to each bolt’s travel distance.
- [#263](https://github.com/darkspinnet/darkspin/issues/263) Restore Wraith’s Ghost Form life drain on dodges at ranks 5 and 6 against campaign enemies.

### 2026-12-15

- Give co-op Operatives their own spawn slots so skipped or empty enemy groups no longer prevent encounters.
- Match co-op Operatives to the map and difficulty, including Haunt Striders on Nocturna, Vaulting Amphiods on Verdanth, Magmatic Brutes on Cryos and all five families on Scaldron.
- [#262](https://github.com/darkspinnet/darkspin/issues/262) Keep Orcus chasing through Ground Slam and Disease Cone approaches and synchronize Juggernaut charge detours with the client.
- [#262](https://github.com/darkspinnet/darkspin/issues/262) Preserve the Juggernaut explosion animation on critical kills and use Dazing Shot’s cursor effect even when aiming at empty ground.
- [#261](https://github.com/darkspinnet/darkspin/issues/261) Let the Hero Editor check item availability when only hidden parts match the item, while keeping active parts and their attachments reserved.
- [#260](https://github.com/darkspinnet/darkspin/issues/260) Prevent repeated movement and basic attack commands from pulling heroes back as Fear ends.
- [#259](https://github.com/darkspinnet/darkspin/issues/259) Reduce hero movement jitter when chasing a fast enemy affected by Fear.

### 2026-12-14

- Unify stable and nightly Windows launcher updates on GitHub Latest and publish the same builds through both download paths.
- [#258](https://github.com/darkspinnet/darkspin/issues/258) Fix heroes freezing for several seconds without collecting a clicked catalyst, part, or quest crystal that was just out of reach during combat.

### 2026-12-12

- [#257](https://github.com/darkspinnet/darkspin/issues/257) Prevent Polaris’s Gravity Orbs from accelerating his own seeker projectiles.

### 2026-12-11

- [#255](https://github.com/darkspinnet/darkspin/issues/255) Generate equipped PvP bot crews from the preset Arena lineup list.
- [#256](https://github.com/darkspinnet/darkspin/issues/256) Reuse Mutation Agent navigation routes and bound detour searches to reduce combat stalls.
- [#256](https://github.com/darkspinnet/darkspin/issues/256) Restore enemy knockback landing animations and keep enemies from resuming pursuit mid-jump.
- [#256](https://github.com/darkspinnet/darkspin/issues/256) Aim targeted projectiles inside the collision bounds so Sage can hit the tutorial Quadra Killer at range.
- [#256](https://github.com/darkspinnet/darkspin/issues/256) Enforce the tutorial’s current ability unlocks for both heroes.

### 2026-12-10

- [#254](https://github.com/darkspinnet/darkspin/issues/254) Finish quest crystal pickups after walking into range and clear the action if the crystal disappears.
- [#254](https://github.com/darkspinnet/darkspin/issues/254) Prevent Merak from starting another attack before his current cast releases.
- [#254](https://github.com/darkspinnet/darkspin/issues/254) Reuse enemy pursuit paths while the target stays in place to reduce horde stutter.
- [#253](https://github.com/darkspinnet/darkspin/issues/253) Restore Ride the Lightning’s rank-based Shock duration in campaign.
- [#253](https://github.com/darkspinnet/darkspin/issues/253) Reduce repeat obstacle collision work during enemy pursuit to ease horde stutter.
- Fill in missing German, French, Polish, and Russian translations for Darkspinner and Fang.
- Fix the tutorial loading stall by resolving the finale trigger and using its full authored enemy roster.
- [#251](https://github.com/darkspinnet/darkspin/issues/251) Play Helix’s first-item tutorial line once when the player collects their first equipment drop.
- [#251](https://github.com/darkspinnet/darkspin/issues/251) Send Sage’s portrait data before the tutorial unlock and preserve the current ability count when she joins.
- Show native Immune combat text when an existing immunity blocks Ride the Lightning’s Shock or other crowd control.

### 2026-12-09

- [#248](https://github.com/darkspinnet/darkspin/issues/248) Prevent a client crash during Merak's fight by attributing Plasma Wall damage feedback to the Blazer that created the wall.
- [#249](https://github.com/darkspinnet/darkspin/issues/249) Limit RakNet retry bursts and back off repeated sends so a client stall does not flood recovery traffic.
- [#249](https://github.com/darkspinnet/darkspin/issues/249) Recover heroes to clear ground when a closing horde fence overlaps their movement origin.
- [#250](https://github.com/darkspinnet/darkspin/issues/250) Make Sage's extra Dendrones burrow when Overdrive ends and return the passive to its two-pet limit.
- [#250](https://github.com/darkspinnet/darkspin/issues/250) Resolve Nashira's Shadow Toss splash against all nearby targets before deciding whether the lob summons a Shadow Fiend.
- Include field captain fights and the damage from defeating hits in campaign bug reports.

### 2026-12-08

- [#247](https://github.com/darkspinnet/darkspin/issues/247) Restore the floor models for passive Cryos fire geysers while preserving their eruption timing and damage.
- [#247](https://github.com/darkspinnet/darkspin/issues/247) Give Homing Blaster shots their native homing mover and use bounded turns for server collision.
- [#247](https://github.com/darkspinnet/darkspin/issues/247) Send the hero's locomotion stop when an enemy knockback lands.
- [#246](https://github.com/darkspinnet/darkspin/issues/246) Complete campaign teleporter transfers and release movement while the server is sending the portal's movement-lock updates.

### 2026-12-06

- [#244](https://github.com/darkspinnet/darkspin/issues/244) Complete the original ability request when native cancellation would otherwise leave primary attacks blocked after a squad ability.
- [#244](https://github.com/darkspinnet/darkspin/issues/244) Change Carrion Shambler's corpse-consumption cooldown from a fixed 15 seconds to the authored ranked cooldown.
- Keep ally nameplates friendly after a hero replacement in Campaign scenarios.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep projected Polaris and Corruptor gravity-orb fallback positions inside the authored cone and distance range.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Arena Syndrome Shift transfer Curse of Weakness at the highest captured rank.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply poison immunity and duration reductions to lingering poison from Stagnant Nova, Cryos Poison Melee, and Nomad Frog.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Share Arena crowd-control diminishing returns across all forms of Terrifying Curse.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use actual creature sizes when Quantum Blink selects a target and slides into contact.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Verdanth Basic Healers choose Rooted Heal as soon as Thorn Dart releases, and keep healing centered on the original cast position.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Load authored NPC graphics scale for server-side calculations that use creature size.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the Shade Drifter’s and Ghost Charger’s actual footprint when their charges sweep for hits.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to the Nomad turtle’s lingering poison.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let normal Polaris use Push and Gravity Orbs against the engaged hero while his threat list is empty.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Nomad Scope’s three support spells separate cooldowns that commit at impact, then resume its phase immediately if the target became invalid.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Spend Power and start cooldowns when Claymore Trap and Turret are placed in Campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Poison and Disease Immunity block Diseased Poison Cloud and spreading plague infections from Orcus.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the Arena map’s modeled scenery for projectile collision and straight-shot impact prediction.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s burn duration reductions to Cryos Plasma Wall.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Arena crowd-control diminishing returns and ranked duration to Chrono Shift’s hero stun.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Soul Link borrow Hardened Mantle and preserve the damage reduction rank of each active stack set.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Nashira’s Shadow Panic spend its cooldown at the hit and end the cast early if its target becomes invalid.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s debuff and damage-over-time duration reductions to Nashira’s Shadow Curse.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Replace worn Eos and Sravana buffs on repeat casts using the client’s Unique modifier behavior.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the Power cost and cooldown when Curse of Weakness lands in Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore build-103 combat event alignment and damage-number signs so the client can identify the attacker and target and display combat feedback once.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Allow difficulty-24 Nocturna replays to start when both Nashira variants are eligible and keep the selection stable on rejoin.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Shadow Cloak’s Power cost, 15-second base cooldown and one-second immunity, and end its stealth and critical bonus on the authored damage and ability events.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Send equipped and live combat attributes in the client’s correct fields, including body scale, immunities and cached weapon damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the full Strength contribution to hero health and bind Skar Beta and Gamma to their authored nouns, stats and ability kits.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the level and rarity scaling for Crit, Dexterity, Dodge, Mana, Mind and Strength catalysts, grant Energy Defense from Deflection catalysts, and show the correct level on ground catalysts.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the winning team on the final Arena results screen when team two wins.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) End each Arena round at ten minutes, awarding it to the team with more surviving heroes, then the higher team health percentage, and choosing a winner at random if both match.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the 24 fire vents in Infinity Arena, including their warning before each damaging eruption.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Spacetime resistance to Pack Brawler, Drakon and Polaris attacks, physical defense to Zelem hybrid melee, and area defense to Polaris’s push.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Lifeforce Siphon’s Supernatural damage bonuses and 12-second base cooldown at both ranks, and apply the caster’s area radius bonus to the splash from Terrifying Curse.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Preserve empty slots before a hero when reloading a saved squad.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Suppression Mechanoid missiles snare at rank one and stun for 1.5 or three seconds at ranks two and three.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Magnos’s Resonance bonus to physical attacks, including physical specials.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment range bonuses to the flight distance of ordinary hero projectiles.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale Dynosphere shields with mission difficulty and party size, and let Arcturus use Twin Laser while Saw Blade Shot cools down.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the authored damage, timing and knockback for Corruptor’s melee, Twin Laser and Shadow Charge.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Poison Cloud and Stagnant Nova poison behavior, and make Hurl Magma pools apply their burn without an added direct hit.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply ranked area resistance to Warp Spawners and Sting Raiders.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep surviving campaign destructibles in the navigation map and clear their blockers when collision ends.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Krel’s three-second passive stun and recharge cadence during Overdrive, and classify Webbed Lightning as channelled area damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Populate the friends leaderboard with saved friends and sort account searches by online status when requested.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Start Webbed Lightning’s cast animation before launch and release the caster at the end of its one-second base channel.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Technology damage bonuses to Zetawatt Beam and Titan Concussive Blast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Trioculists’ ranked Chain Lightning and let Charging Grendels use Headbutt while Charge cools down.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale enemy resurrection range and restored health by rank, and conceal enemies that start their idle phase stealthed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Send horde events to matching doors and gates throughout the level so the Infinity encounter can close both sides.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale Huge Damage objective thresholds with mission difficulty and make Nomad Special Three projectiles use Life damage and energy defense.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipped ranks to Sage’s healing, Field Medic’s cooldown, Rocket Barrage’s projectile speed, Pipe Bomb’s taunt, Arc Weld’s leap range, and Shockwave’s stun.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Deliver party invitation replies and withdrawals to the other player and clear resolved invites.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Count connected mesh reports toward game readiness and include actor footprints in enemy attack selection.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Arcturus’s ranked turret sweep and landing damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Verdanth’s stacking melee slow and apply Nomad Drag’s movement, attack and projectile penalties.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Limit Dynosphere melee to a single target, restore the Distracted Mongrel’s attack, and restore damage scaling for three Citadel melee abilities.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Renew Arboreal Might when recast at maximum stacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Throw Hurl Magma at each eligible campaign hero and apply Exhausted when Burst Shot ends.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the correct defensive rating table row for Resonance and restore inherited damage scaling for six Zelem melee attacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Harrowers pursue and swipe while their jump cools down.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Shockwave’s separate secondary hit arc, let lone Pack Brawlers attack between cowers, and apply Exhausted when Drifters finish a drain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Encode large Blaze lists and maps with the client’s collection count format, and preserve RakNet peers when their open request is retried.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale Necrodactyl poison by rank, limit Drifter Charge silence to rank three, and make Cryos Poison Melee strike one target per swing.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Verdanth attack classifications and let Scaldron Masers resume attacking when Cleanse releases.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Hasters buff eligible allies on their ability cooldown and shoot when no ally needs haste.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Cryos Arena’s geysers and show actual player kills and deaths for each Arena round.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Rezzers revive eligible allies across encounter boundaries while excluding fading and critical-death corpses.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Field Medic Support select allies around the cursor and limit the Beast’s campaign taunt to owners with the matching passive.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Preserve matchmaking setup details and advertise build-103 dedicated topology with both player slot capacities.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the authored landing limits to hero tosses and the narrow arc to Energy Sentinel’s third basic swing.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore authored first-aggro animations, cap horde gate displacement, and let Mutation Agents stop at actual navigation obstructions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Trigger Polaris’s Blink from actual health lost since the last Blink, refresh Vex and Lightspeed stacks at their cap, and restore ranked Ragetusk Enrage stacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Nashira’s two-clone split at one-third health, including when a hit crosses both split thresholds.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Nashira’s ranked clone vulnerability and let the main boss use Toss, Swipe and Pose in the authored order.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Merak’s Chain Lightning hops and the Sinkhole’s two-percent activation chance.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore ranked Webspinner emergence and attack range, and apply the inherited damage scaling to three Verdanth melee attacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Protect enemy affix revivals during their recovery and preserve equipment when the client requests an appearance reset.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Advance the tutorial through both ability unlocks before completing its final step.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Barracudas alternate ordinary shots and Blink, and let Voltroids pass their full charge plus one to nearby allies.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use hero footprints when entering campaign triggers, recognize authorized teleporter routes and keep decorative client proxies from blocking movement.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make destroyed Toxicacti poison nearby creatures on their own side.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Shadow Toss’s launch tuning, let Arachno Strikers attack in melee between shots, and keep Zelem seekers on marked targets.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale Haster and Zelem homing projectiles by enemy rank, and restore damage scaling and classifications for Nomad attacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Skeet’s Darting Attack speed multiplier and give Nashira’s Fiends their ranked Poison Spit.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use Voltroid’s authored discharge damage and clear its charge on release, remove knockback from Arcturus’s falling missiles, and make Strontium Fist’s melee briefly taunt its victim.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Scaldron Blink enemies choose the close attack while Blink is unavailable and let Arachno homing shots select a new target in flight.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Play the HUD Beam Out effect and animation before removing the hero and showing campaign voting.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Merak approach and sidestep between attacks, use Enrage’s ranked healing interval, and keep Beast Charge and Entangling Rush from triggering melee retaliation.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep Laser Tanks in place while their beams persist, cleanse Arcturus before launch, and restore the Maser’s cleanse roll.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Match weapon resale and buyback prices to the level-based values shown by the client.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply area bonuses to Comets, restore Quantum Strike’s lowest damage roll, and summon Fiends only when Shadow Toss misses.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore ranked Nomad Snipe Slow and Tail Zap, correct five Cryos attack coefficients, and classify Cryos poison as damage over time.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Start the first campaign boss after two seconds inside the server trigger and preserve group objective medals when the first player leaves.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Arcturus’s missiles fall faster at higher ranks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let supported homing shots reacquire targets in flight, restore the Quantum State knockback jump, and choose new fear destinations from the unit’s current position.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Skeets circle while Darting Attack recharges and show channeled ability bars from activation through release.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Blitz’s updated gear score as soon as the tutorial starter weapon is equipped.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep RakNet peers connected while traffic is still arriving and time reliable resends from measured round-trip latency.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Play the departure and arrival sequence on campaign and tutorial security and boss pads.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Binary Sentinel’s pull and push briefly hold eligible bosses and restore Corruptor’s directed panic movement.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use each Gravity Orb’s own rank, restore Corruptor’s orb recovery, and apply Drone Rage’s ranked attack speed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Respect Nomad shield facing, restore Ride the Lightning’s ranked Shock, and allow Lifeforce Siphon to maintain its channel beyond cast range.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep cumulative loading readiness through co-op rejoin and restore the first two campaign missions’ staged ability unlocks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Grasping Dead’s aura on the caster and correct damage classifications for Plasma Sentinel Support, Claymore Trap and Turret Trap.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Curse of Weakness’s extra pulses, Delaying Sphere’s ranked size, and Nashira’s four Swipe animations and impact reach.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Correct Cryos charge and Mutation Agent aura damage classifications, and let malfunctioning Cryos air conditioners freeze only creatures their wave damages.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the authored factory vent passive even when the vent has no creature class, and suppress Homing Swarm’s unwanted target-facing turn.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Drifter’s persistent life drain and Firebomb’s rank-based burn stacks, and let Mending Tanglids act between heals and roots.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Pyrachnids’ fire passive from spawn until death and restore the planet’s agent selection for campaign spikes using the authored encounter rules.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Find offline players by their public persona and add them to friend or ignore lists while they are offline.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Repulsion Wave reach targets as its ring expands and show the appropriate ring effect for the equipped rank.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Nashira and Corruptor fear their selected Shadow Panic target and apply the movement to the affected co-op player.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale Orcus’s Ground Slam, Disease Cone and plague damage by boss rank.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Orcus’s basic melee wind-up range, contact arc, Life damage and impact effect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Limit campaign mission objectives to the five the game can display and keep Loot Crystals visible when resuming older missions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Pouncing Stalkers’ rank-based self-resurrection windows and show when a Stalker can revive.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Quantum damage bonuses and defenses to Gravity Storm, Wormhole, upgraded Repulsion Wave and Quantum State’s area hit.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Split the weapon damage from Seraph-XS’s grenade among the targets in its blast while retaining the 20% bonus for each target.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Shadow Sting add a flat bonus to later physical hits based on the original hit and the caster’s Dexterity.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Essence Volley keep the damage bonus from the souls consumed by that cast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Check Corruptor’s Disease Cone throughout its breath and use the primary plague’s rank-based damage and duration.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Tree of Life’s 16-second cooldown and 8–14 expiration heal at rank two and above.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the caster’s healing critical chance before target healing reduction for Field Medic Support, Tree of Life, Necro Random, Support Healer Basic, Strangling Briars and Sporogenesis.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Merak’s Chain Lightning Bolt priority and let him use melee between casts.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply gravity orb and sinkhole forces through the client’s gravity field, and restore damage and knockback when a gravity orb expires.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make running charges add to the hero’s ordinary movement speed bonuses and make Phantom Charge slide at eight times combat speed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Share the party’s matchmaking status and each member’s choice to stay in the party, including when a member rejoins.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore companion class movement speeds during following, pursuit and Beast Charge recovery.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Lightning Ball’s higher-rank impact damage, secondary damage and projectile speed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Thorn Bark’s rank-based melee reflection in campaign and Arena and credit reflected kills to the defender.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale ordinary NPC heals with party size and mission difficulty.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Cryos Fiery burns their rank-based stack limits and refresh their three-second duration when another stack lands.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Remove duplicate defensive bonuses from Citadel Fragbots and Laser Tanks and correct the extra damage bonus on captains.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Include the triggering attacker in Quantum State’s area hit when it is within range.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Roar of Derision charge to open ground and taunt enemies on arrival.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Technology, Energy and area damage bonuses and defenses to SRS-42’s Rocket Barrage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep eligible campaign party members together when matchmaking and cancel stale party searches as a group.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply build-103 limits to hero attack speed, cooldown and channel timing, and to the movement bonus from equipped parts.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let campaign players vote to remove a teammate, block rejoining that mission and party until ship return, and notify the remaining players.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Campaign players choose individually after a mission. Wait for every choice or the timer, return players who collect rewards to their own ships, and start the next mission once all continuing players are loaded.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let ship party leaders remove a member and distinguish kicks and disconnects from voluntary departures.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Strangling Briars’ alternating slow strength and its 20% and 10% root chances at ranks seven and eight.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give replacement weapon stats to heroes missing the corresponding limbs and restore Thorns catalyst damage against melee attackers.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Arena item scaling, the Arena health bonus and class stat limits to heroes in ranked and unranked matches.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Align voluntary hero swaps with the deck’s 15-second cooldown in campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Limit Ghost Form’s dodge to eligible physical hits, let projectiles pass through, and restore its four-second duration at even ranks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use each hero class’s authored movement speeds in and out of combat.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Charge Pipe Bomb’s authored Power cost and restore all four impacts of Verdanth’s Ground Slam.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the ability owner’s highest matching equipped rank, including when you use a reserve hero’s support ability from your squad bar, and show that rank in the client.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Preserve hero health and Power percentages when catalysts change their maximums and when the Field Medic health buff starts or ends.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the authored defense and critical ratings for unowned enemies and restore attack priorities for Baby Mortar, Creature X, Stagnant and Verdanth Special One.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Honor equipped control immunities on verified campaign attacks, Surefooted on root and slow effects, and extra deployment protection after landing in campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the half-second campaign and one-second Arena global cooldown to ordinary registered hero abilities, and charge Omni Shield, Field Medic Support, Strangling Briars, Dimensional Rift and Meteor Strike at their authored payment points.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply diminishing returns to verified Arena roots, taunts, Phantom Silence, stuns, banishes, shocks and fear from Death’s Embrace.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use authored collision shapes on supported projectile paths, split SRS-42’s basic blast damage among targets, and let every Rocket Barrage shell damage enemies throughout its blast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale summoned pets’ starting attributes from their owner and apply the resulting defenses and critical ratings to supported pet combat.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Prefer eligible enemies already on an NPC’s threat list and direct newly spawned Baby Toss Sloths at the original target.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Preserve roots during Repulsion Wave and Quantum State knockbacks and honor boss knockback immunity in campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the completed campaign difficulty, boss completion time, awarded DNA and separate mission and chain statistics on the results screen.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Include offline players in global leaderboard standings and keep nearby rank pages consistent as scores are saved.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show authored knockback and pull trajectories for supported enemy attacks, Repulsion Wave, Quantum State and deployment, including for co-op teammates.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Carapace’s difficulty-scaled damage limit per hit to enemies spawned with the affix.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Drifter’s authored Ghost Charger speed bonus at each rank and combine it with other movement effects.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Phantom Charge a separate arrival hit against its selected target when it finishes within reach.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Scale eligible co-op heroes against the campaign mission’s gear range, including their core attributes and ordinary Basic attack damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Activate the equipped Mana Shield, Shock Field, Damage Reduction and Attack Speed Boost item effects in supported combat paths.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply area-radius bonuses to Death’s Embrace and area-duration bonuses to Strangling Briars and Dimensional Rift, and make Strangling Briars pulse as soon as it lands.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Open another regional lobby when ten players fill the current room and keep returning players in their existing lobby.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Grant ten supported squad passives during Soul Link, including Rampant Growth, Gravity Tempest, Resonance, Lightspeed Tempest and Crushing Dread.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Correct Char’s cost to summon or enrage his elemental, apply burn immunity against Citadel plasma pools, and use Titan’s effective Energy Defense when generating his shield.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Charge Char’s Power when the summon or enrage lands and preserve an active enrage when recasting at maximum stacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let each Phantom Burst projectile damage enemies throughout its blast, up to four hits per enemy per cast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Boomer switch between Charge and Smash based on cooldown and distance, and correct five other enemy attack distance checks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let intangible targets pass through supported campaign projectiles and apply Fireball’s contact rules to Char’s elemental.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Include the chain bonus for each additional planet in cash-out rewards and round the displayed and awarded rarity chances after the daily bonus.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Sprite’s authored healing amount and ally priority in campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Correct exported basic ability IDs for all 100 heroes and make Gravity Well gain damage with distance up to its authored radius.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Respect matchmaking search deadlines while retaining unranked bot fill at the 30-second boundary.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Polaris’s ordered attacks, independent cooldowns and Mark Seeker’s minimum distance.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Exclude intangible targets from Psychic Storm and Sprite healing, and apply Enrage as flat damage on eligible pet attacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use Elements and Energy damage for the aura around Char’s enraged elemental.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the authored science and damage source for five Zelem attacks and the correct enemy science pools in later campaign and replay missions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Accept the two shipped near-planar navigation meshes and stop heroes at a reachable point when their requested destination is blocked.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Terrifying Curse to its selected target after the cast wind-up and let targets at ranks five and six keep attacking while immobilized.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Verdanth roots’ response to the matching vine death and retain their updated state for rejoining players.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore recipient effects for Grasped, Weakened and Spirit Catcher in campaign and Weakened in Arena, including after rejoin.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Spend Power and start cooldown at the authored point in Webbed Lightning, Lightning Tempest, Rocket Barrage, Twinblaze, both Soul Ravager abilities, Lifeforce Siphon and Web Transfusion.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Carrion Shamblers roll a 50% chance to seek a corpse within 20 units and skip enemies killed by a critical hit.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Harrowers roar when their jump target dies or moves beyond reach during the wind-up, and place Trapped Soul effects relative to the hero’s footprint.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply only physical damage bonuses to Twinblaze, restore its ranked projectile trails, and make higher-rank Leucopods fire faster bolts that lead their targets.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the authored damage flags to Exploder Scarab detonations while retaining Technology damage and Energy defense.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Place Polaris and Corruptor gravity orbs near hero positions and let Nomad Drones choose their own hostile targets.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make heroes approach loot and health obelisks to their authored ranges and release the interaction after 0.6 and 1.4 seconds respectively.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply diminishing returns to repeated Strangling Briars, Entangling Rush, Phantom Charge and Dimensional Rift controls in campaign, and let curse immunity block Nashira’s Shadow Curse.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Send the registered icons and effects for Quantum State and its four reactions, and let players in solo parties receive invitations from other parties.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Fill the damage value on hero-profile tooltips that declare an explicit damage token, including Magnos’s two abilities.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Stagnant Nova’s ranked recovery, Drainer Melee’s damage scaling, and the authored damage flags for Stealth Attack and Bite.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Value parts with a missing saved cost using the installed level-based price formula.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the equipped Deploy Bonus protection after landing in campaign and retain the shield through co-op rejoin.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore 12 missing ability labels and descriptions on hero profiles, and link Blitz’s abilities to their correct text.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the distance and speed of Arcturus’s landing knockback and limit rank-three Saw Blade Shot target leading to 45 degrees.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Orcus’s Biosoid servants room to spread out and make Nomad Drag choose Taunt on its own cooldown.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Range Increase to Twinblaze, both Soul Ravager bursts, Lightning Tempest and the Rocket Barrage descent.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Nomad Drag’s slow to combat companions and restore its effect behavior when spheres overlap.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore ranked projectile speed for Suppression Mechanoids and Nomad Special Three and give Rezzers their one-second wind-up before casting Resurrect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore tutorial actor variants, including the introductory Quadra’s health and the Chlorosaurs that drop no orbs, and restore Psychic Storm’s damage roll.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Laser Tanks their stationary wind-up and let nearby eligible creatures react to Exploding Tree and Nightmare Vine deaths.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let ungrouped players from the same co-op game assemble in one ship party through the client’s game key.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Report ship-party joinability with the native open and closed values, and let party leaders update shared attributes after promotion.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Recall Pain Hounds to their owner when they stray more than 25 units away in campaign or Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Vampiric Leaper jump distance and ranked recovery, Probability Assault’s full wind-up and release, and the Laser Tank’s unscaled base damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Necrotic Plants apply Fear to eligible creatures within four units after the authored 0.2-second delay.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the authored Blazer entrance before Plasma Wall and keep passive Cryos geyser cracks out of the destructible roster.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Move ground companions through active horde gates with their red beam effects and seven-unit limit.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show teammates’ sampled movement positions while they’re walking or following, and use enemies’ first-alert reactions when a nearby ally alerts them.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make TNX pressure switches open and close their authored covers, including collision and rejoin state.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Display active objectives as in progress until a medal is earned and allow ordinary campaign rosters to repeat a noun drawn from different pools.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Correct wide text and vector byte order in the offline PROP converter.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Broadcast each player’s party key to the game roster and connect Security Switches to their authored cover events.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Doppler and its clone split to opposite sides of their target, and restore Rocket Barrage’s target reticle and release animation.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the five authored maps for random Arena matchmaking.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Clear the catalyst slot and play its cue on a world drop, and scatter dropped catalysts around the hero.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep Rooted Heal channeling while an eligible ally remains in range, and let Merak’s Cryos summons emerge in different directions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let grounded enemies wander when they have no other idle behavior, and vary the time between Dysfunctional Ecostabilizer warnings.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Blastopod’s deployed stance on rejoin and notify the party when a hero is trapped or freed by a cage or lockdown.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Share excess hero healing with living reserves when Soul Link is active.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore nine ordinary spikes in alternate map layouts and apply overlap exclusions to the whole affected marker set.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make resurrection capsules and quest crystals resolve immediately.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep enemy affix auras active until the source corpse is removed, and show Quantum aura modifiers on party heroes and companions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Correct rank-three Nomad poison pools from 10–16 to 8–16 damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show committed party cash-out rewards and each player’s accumulated medal totals on campaign results.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the authored first-aggro entrances for stealthed enemies and preserve marker target IDs and asset overrides when importing content.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show party equipment awards to active teammates and play the trapped and release poses for cage and lockdown effects.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show modifier descriptions in combat tooltips and use the known rank when sending ranked modifiers.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Target Lock stacks and its full-stack glows, and let defeated Gravity Wells drop their authored resource orbs.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Notify room members when a player disconnects or logs out, and attempt an immediate in-game close notification on administrative disconnects.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Prevent confirmed melee and projectile sequences from restarting a locally predicted animation.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use the authored Citadel laser beam anchors, and identify tutorials correctly in game-state updates.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give eligible campaign sidekicks a 10% Loot Find bonus and show its buff icon.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Read exact marker names and trigger volumes from build-103 content, including the two-second dwell before the first-mission ability unlock.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Remove the extra captain body scale bonus and round native DNA drops to the nearest integer.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Rampant Growth on nearby allies and remove scripted effects by their own asset names.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Load Holodeck’s shared navigation and keep purchased weapons at the rarity shown in the vendor.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore horde doors during dungeon setup and remove used obelisks after their animation.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore horde gate beams, Nashira’s arrival and summon effects, and the Plasma Sentinel pet landing effect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use Omicron’s authored drone orbit, show Krel’s charged stun in campaign, and expire Doppler duplicates ten seconds after spawning.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Center leaderboards on the signed-in player and add new friends and upgrade purchases to the profile feed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Return specific hero save error messages and show the selected deck’s gear score in Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Place tutorial health and power capsules when the mission starts and allow enemies to drop their authored orbs.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Match the XML declaration length expected by the game’s response parser.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Nestle enemies’ ranked wandering, facing and recovery pause.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Remove departed players from transient presence lists while keeping saved friends visible offline.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Keep Nashira Fiends clear of their owner’s line to the target before they spit poison.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Send the next combo index for ordered basic attacks and reduce repeated Meteor Strike, Shockwave, Ride the Lightning and Shock Field control in campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Drainer overload warning stages and target-facing orbit direction for Scaldron Basic Copters and Verdanth Basic Skeets.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the equipment-granted deployment shield after Arena swaps.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Account for creature body bounds when resolving projectile blasts and split Missile Tempest damage among creatures inside the blast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Citadel Special Four enemies repair before pursuing and use Piston Punch when Ground Slam is unavailable.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Mending Tanglids prioritize healing nearby wounded allies and use Entangle to draw allies’ attention to the victim.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Have Verdanth Oozes back up and grow before pursuing a melee attack while they can still gain stacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Cannonator’s forward muzzle offset and the plasma flame effects on deployment and recall.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show ranked Binary Sentinel Support and Poison Nova effects, and spend Binary Sentinel Support’s Power and cooldown when the wave fires.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Verdanth Picky separate nearest melee and farthest charge targeting.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Corruptor boss HUD ownership during the two-stage encounter and show localized hero names in the profile feed.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Return specific failure codes for rejected party joins, missing list members and invalid matchmaking requests.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Nashira’s split movement and duplicate death effect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore authored enemy idle poses and Nomad Ruption’s passive smoke.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Enable Arena lobby stats once a round finishes and preserve squad selection until preparation starts.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the campaign departure message before removing the player from the roster, and avoid replaying catalyst acquisition notices when the grid is full.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show authored progress notices for enemy clears, damage objectives, quest crystals and health obelisks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Sage’s sapling summon effect at the caster before the sapling appears.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use each hero’s authored critical death animation in campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Charge Syndrome Shift, Gravity Well, Zetawatt Beam, Dazing Shot and Sleeping Cloud after their windups, preserving Power and cooldowns if interrupted before then.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Charge Delaying Sphere and start its muzzle effect when the sphere is created.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Count an ability’s cooldown from activation when its Power is charged later, and preserve global cooldown exemptions.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply crowd-control diminishing returns to hero taunts from Charged Fist, Roar and Shielded Sentinel’s active ability in campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Respect crowd-control diminishing returns for the root from Virulent Vines and the silence from Pummel while preserving their other effects.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Grappling Pulsars use Puller at close range and give Fast Swipe its own five-second cooldown and 1.64-second release.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment duration bonuses and reductions to Fire Ravager’s basic burn and Poison Nova while keeping their authored damage cadence.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment duration modifiers to Energy Sentinel Basic’s and Fire Tempest Support’s healing reduction.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Buff Duration Increase to Lightspeed Tempest’s haste in Arena and keep that duration when it stacks.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment duration modifiers to Lightning Tempest’s vulnerability and preserve its accepted duration as stacks refresh.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Count destroyed fixtures with marker ID zero toward the destructibles objective.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Have Cryos Sleep Rezzers check live distance before casting Sleep Mushroom and use their melee fallback when it is unavailable.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let bosses with authored Stealth Detection retain and attack cloaked targets in campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore threat from timed campaign taunts, including Shielded Sentinel’s active ability, Charged Fist, Beast Roar, Roar of Derision and Pipe Bomb.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Seed Corruptor portal minions with threat against active heroes when the minions spawn.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore all 17 server-owned trees and their collision bounds in Verdanth Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Have Nomad Shielders check positioning before Bash and honor their Bash and Grenade distance thresholds.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Polaris summon new gravity orbs on his authored cooldown while earlier groups are still active.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the gravity-orb feed beam to its summoner until the orb destabilizes.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Count Polaris’s Push and Mark Seeker cooldowns from cast start and resolve Push against its live impact arc.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Nomad Ruption reconsider Hurl Magma as soon as its melee attack releases, with a separate melee cooldown.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Time Ravager’s flat movement haste to heroes and attack-speed haste to Beast, Pain Hound, Fire Tempest and Sage companions, including when Soul Link grants the passive.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Thorn Bark’s aura and the hit effect when it reflects damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let players destroy Arena Pipe Bombs before they detonate, using their owner-scaled health.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Play the authored unroot animation before Tanglids and Scaldron Thornos attack from their rooted startup.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Corruptor’s stage entrance and health-threshold taunts.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show authored team colors on Arena Beasts, Pain Hounds and Fire Tempest elementals.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Play the Strontium Fist’s Lowblow entrance after its pre-combat movement stops.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show the authored idle effect on dropped equipment and quest crystals, including after reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Launch targetless Affliction Bolt from the deployed hero’s authored offset in campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Soul Link share Time Ravager’s attack-speed aura with nearby allies.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Nomad Spacetime Agents check Blink before pursuing a Cage cast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Localize default squad labels in the profile.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Electron Sphere deal splash damage when it hits an obstacle or reaches its maximum range in campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Electron Sphere’s secondary lightning reach targets whose bodies intersect its radius and skip intangible enemies before choosing candidates.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Load authored navigation images with one or nine layers and restore the eight Necrotic Plants on the Nocturna survival map available through developer warp.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Ghost Form spend Power and grant projectile protection after its windup, and end the cast animation after the release wait.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore the Distracted Mongrel’s sideways run and five alert animations before it returns to attacking.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Merak’s melee and Chain Lightning detect cloaked heroes, and apply Shock using the actual recipient’s immunities.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Rewind shorten the next attack cooldown for nearby allied combat pets in Arena without interrupting an attack in progress.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Probability Assault spend Power and apply its reactive buff when the windup finishes.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Packfly effects at every boost tier and restore the active tier after reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Omicron’s six homing-stun variants separate cooldowns for missiles and melee, and let them choose their next attack as soon as either cast releases.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply shared crowd-control diminishing returns and the caster’s saved debuff duration bonus to Probability Assault’s stun and banish.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Flame Surge stop at modeled Arena scenery while still piercing enemies it reaches before the obstruction.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Limit Webbed Lightning to one hit per enemy per cast in Campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Webbed Lightning’s shock on each qualifying impact and let it expire separately for each enemy.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show enemy self-resurrection effects in valid slots and replay active effects after reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let allied combat companions, Sentry Drones, and Sprites move faster under Time Ravager’s aura, including when Soul Link grants it.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Cannonators switch between their projectile and melee attacks at their authored release times while tracking each cooldown separately.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Nashira’s split shader on the original and clones in valid attachment slots and replay it after reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Soul Link spend Power and grant reserve passives after the windup, with its duration scaled by the hero’s buff-duration bonus.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Tree of Life spend Power and release the caster when the tree spawns after its windup.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Count Nocturna Special Homer’s ranged cooldown from cast start and commit it when the missile launches.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Nashira’s clones the native threat alert for the target selected before she splits.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Lightning Tempest’s area damage wherever each bolt ends, including when it misses its aimed target.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment duration bonuses to Time Ravager’s basic slow and let Surefooted resist it in Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Slow Immunity and Surefooted resist Exploder Scarab Daze while preserving explosion damage.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Burn Immunity prevent Nova Firebomb’s burn from starting or refreshing in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Affliction Bolt choose replacement enemies using its authored projectile radius and distance from its caster.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Arboreal Might spend Power and grant or refresh its stack after the windup.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Nomad Snipers check whether their current target needs Slow and reconsider their next attack as soon as one releases.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Knockback Immunity resist Ground Slam’s knockup while preserving the hit damage in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Rewind reach moving Campaign allies whose bodies overlap its blast.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Enrage’s healing ticks use the caster’s healing bonuses and critical chance when cast on an ally.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Knockback Immunity block the displacement from Nomad’s follow-up charge in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Slow Immunity and Surefooted prevent Nomad Snipe from applying its slow.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Essence Volley’s homing shots stop at modeled Arena scenery.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Center Phantom Burst’s explosion on the wall when scenery stops its shot before an enemy.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Knockback Immunity resist a gravity orb’s detonation without affecting its damage or pull in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply equipment duration modifiers to Webbed Lightning’s shock and use its one-second base duration at rank two and above.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Fire Ravager’s blast, Missile Tempest’s basic missiles, and Electron Sphere detonate at modeled Arena scenery and skip intangible targets in their splash.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Zelem Hasters reconsider haste immediately after either cast and keep the shot and haste cooldowns independent.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Make Quantum Blink spend Power and start immunity after the windup in Campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Knockback Immunity resist the Corruptor’s Shadow Charge displacement in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Slow Immunity and Surefooted resist Haunt Lockdown’s opening snare.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Charge Meteor after its impact delay and Time Lapse at its hit in Campaign and Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Grendel reconsider Charge as soon as Headbutt ends and start Headbutt’s own cooldown at contact.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Syndrome Shift transfer Chilled and Slow Nova from allies to enemies in Campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Campaign crowd-control diminishing returns to Death’s Embrace and Krel’s passive stun.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Slow Immunity resist the Gravitic Stabilizer’s slow in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give each Gravitic Stabilizer contact its own Surefooted roll and preserve that roll across a reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Scaldron Doppler clones their original’s first eligible threat target at birth.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Ghost Chargers use Pose while Charge cools down and reconsider their attacks when Pose ends.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Soul Link borrow Charge Field and share its critical-rating bonus with nearby allies.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to Cryos Plasma Lightning and Sleep Mushroom.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Ray Killers reconsider Energy Buff and their beam on release, with independent cooldowns.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Skip party-size damage scaling for Shade Drifter’s Charge and drain aura and for Ruption Burn, as their installed scripts specify.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply duration reductions to Citadel Special Two’s Homing Stun snare and stuns.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let the Dysfunctional Ecostabilizer damage all targets in one freeze wave and freeze survivors that lost health.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to the roots from Mending Tanglid’s Entangle and Verdanth Rootmob’s melee.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Remove Nashira’s original body when its 7.57-second death animation ends.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Resolve Polaris’s Push from the front of his footprint and use its authored hit arc and distance falloff.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Death’s Embrace use the caster’s debuff duration bonus in Campaign.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Persistent’s rezzing effect before death and keep it through the revival recovery.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to On Fire without changing its tick interval.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let an enraged Beast with the owner’s matching passive taunt nearby Arena heroes.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Restore Pain Hound’s materialization effects and keep it out of combat until its entrance finishes.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Use authored creature bounds when homing shots search for replacement targets.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Give Scaldron Basic Mines their death animation and remove triggered mines as soon as they explode.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to Cryos Fiery burn and stop its ticks when the burn expires.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Show Reflective and Shifted shaders on Campaign enemies and restore active shaders on reconnect.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Soul Link borrow Target Lock and build its damage bonus while the linked hero stands still.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply Grasping Dead’s movement slow to Arena heroes and show its aura while borrowed through Soul Link.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply duration reductions to Nova Firebomb’s burn and let Poison and Disease Immunity prevent Cryos fungus poison in Chain.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) End Dance Emote when the hero takes damage in Campaign or Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Attach the void-zone effect to Shadow Spawn during its entrance and restore it for players who reconnect in time to see it.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply and clear Puller’s reaction through the target’s move animation override.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Let Syndrome Shift transfer Concussive Blast’s snare and Flak Cannon’s slow in Arena.
- [#242](https://github.com/darkspinnet/darkspin/issues/242) Apply the struck hero’s duration reductions to Verdanth Slowing Melee, including at the stack cap.

### 2026-12-05

- Split oversized daily and migrated legacy log ZIPs into numbered ZIP parts capped at 25 MB for GitHub attachments, including existing archives, while retaining admin downloads and seven-day expiration.
- Preserve recent detached-client, Lua console and legacy diagnostic logs across launcher restarts, expiring them after seven days instead of deleting them at every startup.
- Exclude cosmetic details from server inventory capacity, matching build 103 and preventing false inventory-full warnings after converting equipment.
- Stop charging DNA when converting inventory items into cosmetic details, matching build 103's conversion behavior and preventing the balance from dropping after reopening inventory.
- Include the local server's startup, latest player mission entry and recent transition failures in bug and crash reports beyond the one-minute log window. Modded sessions use their own server evidence.
- [#240](https://github.com/darkspinnet/darkspin/issues/240) Stop moving heroes at their actual campaign portal entry position and trigger ally follow only on relocation. Keep the portal's movement hold on the hero who entered.
- [#240](https://github.com/darkspinnet/darkspin/issues/240) Restore the Gravitic Stabilizer slow modifier on rejoin and avoid repeated movement updates while its visual effect waits for a free slot.
- Remove routine successful UDP payload dumps, NPC movement write confirmations and accepted-movement spam from ordinary logs, and summarize repeated projectile geometry fallbacks while retaining failure and stall diagnostics.
- Rotate local launcher logs into darkspin/logs/YYYY-MM-DD.log daily in UTC, compress closed logs, and retain seven dates, including safe migration of the former darkspinner.log and report capture across rollover.
- [#240](https://github.com/darkspinnet/darkspin/issues/240) Allow resurrection capsules on later missions and randomized replays using Floating Isle instead of applying the first campaign mission's exclusion to every use of that map.
- [#240](https://github.com/darkspinnet/darkspin/issues/240) Recover NPC birth positions beside blocking scenery on the same navigation component instead of aborting dungeon startup when the nearest terrain point is obstructed.
- [#239](https://github.com/darkspinnet/darkspin/issues/239) Restore ordinary campaign portals' authored half-second departure and arrival animations, holding movement through the transition without granting tunnel immunity.
- [#239](https://github.com/darkspinnet/darkspin/issues/239) Reduce unnecessary NPC combat-record copies during world polling by filtering candidates before copying snapshots, addressing a hotspot captured in delayed-gameplay reports.
- [#238](https://github.com/darkspinnet/darkspin/issues/238) Let Dendrone corpse cleanup own deletion when a pet dies during burrowing, preventing the old recall timer from deleting it early and sending a duplicate deletion later.
- [#238](https://github.com/darkspinnet/darkspin/issues/238) Keep placed tutorial health and power capsules available until collected instead of deleting them after the dropped-orb 30-second lifetime.
- [#238](https://github.com/darkspinnet/darkspin/issues/238) Restore Elemental Guardian's authored Fireball attack animation and facing in campaign and arena combat.
- [#238](https://github.com/darkspinnet/darkspin/issues/238) Retain the tutorial boss teleporter's Lua contact authority when committing dungeon setup, preventing failed portal entry from rejecting movement and interrupting tutorial completion.
- [#238](https://github.com/darkspinnet/darkspin/issues/238) Align the tutorial boss teleporter's replacement anchor with its authored build-103 rotation instead of leaving it at zero rotation.

### 2026-12-04

- [#237](https://github.com/darkspinnet/darkspin/issues/237) Apply catalyst primary-stat changes to Strength for Sentinels and Dexterity for Ravagers, and preserve Titan's authored per-target weapon-damage split through final damage projection.
- Exclude AI companions from attached-effect delivery acknowledgements so retired slots can be released, and let Gravitic Regulator slows continue when their cosmetic effect must wait for a free slot instead of disconnecting the gameplay peer.
- [#237](https://github.com/darkspinnet/darkspin/issues/237) Correct Sentinel ability scaling from Dexterity to Strength and Ravager scaling from Strength to Dexterity, matching build-103 player classes in gameplay, healing and profile damage projections.

### 2026-12-03

- [#190](https://github.com/darkspinnet/darkspin/issues/190) Initialize NPC pursuit goals fully so Grappling Pulsar and other target-following NPCs retain their intended native stopping distance instead of reducing it to zero.
- Defer passive-aura visuals when native attachment slots are full instead of letting their allocation failure disconnect the gameplay peer and freeze combat, companions, hero switching and teleporters.
- [#190](https://github.com/darkspinnet/darkspin/issues/190) Reconcile the native mover when fear ends so Stealther melee no longer damages a hero left beyond its visible reach; use current hero positions when melee and idle recovery choose attack or pursuit.
- Reconcile NPC movement stops through build-103 physics updates instead of teleport commands, preserving the final stop and facing.
- Reset Plasma Wall segment scale through object reflection instead of sending an unintended linear velocity.
- [#236](https://github.com/darkspinnet/darkspin/issues/236) Keep fixture, Drainer and Corruptor death publication and cleanup running when a retriable quest callback fails, extending the protection beyond ordinary attacks.
- [#236](https://github.com/darkspinnet/darkspin/issues/236) Support the build-103 quest console-log callback and keep committed enemy death packets publishing when a quest callback fails, preventing dead enemies from remaining visible with stale health.
- Make Laser Tanks and other cone attackers pursue moving heroes using current path positions, and check persistent laser hits against those positions instead of stale command-start poses.
- Keep gameplay polling outside the peer outbound lock so world scans cannot block combat acknowledgements and retire an otherwise live connection.
- [#190](https://github.com/darkspinnet/darkspin/issues/190)/#235 Resolve ground NPC births on their own navigation layer so invalid authored spawn points cannot leave server positions over 100 metres from the client.
- [#193](https://github.com/darkspinnet/darkspin/issues/193)/#235 Restore Invincitron drones' owner-bound native orbit and non-targetability, and forecast their installed orbit instead of a two-metre, six-second approximation.
- [#233](https://github.com/darkspinnet/darkspin/issues/233) Restore Affliction Bolt's authored native homing, current owner targeting and installed center geometry, and integrate its curved trajectory before movement instead of turning only after each straight segment.
- [#233](https://github.com/darkspinnet/darkspin/issues/233) Publish queued NPC projectiles promptly instead of waiting for the periodic 100 ms delivery sweep.
- [#233](https://github.com/darkspinnet/darkspin/issues/233) Initialize living NPCs with a stationary native goal at birth instead of letting them wander toward a default goal before their first action.
- [#233](https://github.com/darkspinnet/darkspin/issues/233) Refresh companion follow goals throughout owner movement and initialize the native full-goal cache; stop Sage helpers without briefly rewriting their position.
- [#235](https://github.com/darkspinnet/darkspin/issues/235) Let Mechanoids pursue and use melee attacks while their ranked Homing Stun rocket cooldown runs, resuming action selection after the rocket release instead of waiting idle for the full cooldown.
- [#235](https://github.com/darkspinnet/darkspin/issues/235) Make Plasmatic Seeds damage nearby enemies and destructibles after their explosion delay, allowing chain explosions, instead of applying fear.
- [#235](https://github.com/darkspinnet/darkspin/issues/235) Bound ordinary NPC pursuit detour searches so unreachable targets near closed Horde gates cannot monopolize the gameplay lock through unlimited obstacle-edge searches.
- [#235](https://github.com/darkspinnet/darkspin/issues/235) Preserve authored security-teleporter marker scales, including Glacial Rift's enlarged boss portal, instead of recreating every presentation anchor at scale 1.
- [#235](https://github.com/darkspinnet/darkspin/issues/235) Refresh campaign Continue rosters when heroes are edited within the same deck, resetting carried resource maxima and catalyst bindings when membership changes.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Limit ambient Exploding Scarabs to nearby pairs using their aggro and alert ranges, and cap ordinary horde waves at two independently of ambient Scarabs; replace excess selections with eligible minions where possible while preserving boss summons.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Preserve the killer's identity in HP-zero death events so the installed collectible-crystal objective can admit its authored drops.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Let Enrage remain active on different allies independently instead of rejecting another recipient while a previous buff exists.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Let Kinetic Wave knock back captains according to their native NPC type while retaining authored boss and status immunities.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Complete Kinetic Wave and Gravitic Well landing-animation cleanup when AI reserves another action during the forced-movement hold.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Attach Death Nova's countdown flash to its caster instead of emitting the shader at a world position.
- [#234](https://github.com/darkspinnet/darkspin/issues/234) Allow the Corruptor's existing seeded replay chance on every Scaldron map at campaign finales instead of restricting it to scaldron_4.
- [#233](https://github.com/darkspinnet/darkspin/issues/233) Apply Shooting Star's primary-stat and damage bonuses to its full speed-dependent damage range instead of adding an unscaled, prematurely rounded speed bonus afterward.

### 2026-12-01

- [#231](https://github.com/darkspinnet/darkspin/issues/231) Vary seeded extra enemy science types on Invasion and Apocalypse replays instead of repeatedly using Cyber, preserving static campaign composition.
- [#231](https://github.com/darkspinnet/darkspin/issues/231) Send the catalyst pickup animation to the collecting player after stopping movement, matching the animation already shown to other players.
- [#231](https://github.com/darkspinnet/darkspin/issues/231) Select installed critical death animations from the killing attack's damage source and type so their native blood and elemental effects can play.
- [#231](https://github.com/darkspinnet/darkspin/issues/231) Include native healing-number and blood display preferences in client diagnostics to distinguish hidden presentation from missing healing or effects.
- Explain Fang launch failures with a troubleshooting link, and stop before starting the game and open the guide when Fang remains missing.
- Compact the installer to fit the launcher window, hide runtime verification status during installation, enable Steam Play integration by default and simplify shortcut descriptions.
- Defer launcher configuration, saves and runtime initialization until DarkSpinner is copied beside the game; carry administrator acknowledgement through a one-time relocation flag and save it only at the destination.
- [#230](https://github.com/darkspinnet/darkspin/issues/230) Stop Botanical Tunneler profile lookup from recursively reentering itself and stalling the local server during mission startup.
- [#230](https://github.com/darkspinnet/darkspin/issues/230) Protect Pouncing Stalkers from damage throughout their native resurrection animation and restore the authored 60% health recovery.
- [#230](https://github.com/darkspinnet/darkspin/issues/230) Use Pyramander's native facing-relative projectile lead limit, root-based aim and center launch.
- [#229](https://github.com/darkspinnet/darkspin/issues/229) Preserve accepted basic projectiles when a later action is rejected and reliably delete their client objects when hero switching or teardown stops their flight.
- Enforce purchased Hero Genetic Upgrade stat caps in gameplay and hero profiles using build-103 class limits and rank scaling, including capped core attributes when deriving health, power and ratings.
- [#229](https://github.com/darkspinnet/darkspin/issues/229) Let Gravity Well pull captains according to their native NPC type instead of treating every encounter leader as an immovable boss.
- [#229](https://github.com/darkspinnet/darkspin/issues/229) Restore Grendel's attached charge dust through the charge and outro, removing it on interruption or death without changing authored movement speed.
- [#229](https://github.com/darkspinnet/darkspin/issues/229) Replace repeated Mark of Zelem instances according to its native unique modifier rule and retain reticle effect slots until removal commits.
- [#228](https://github.com/darkspinnet/darkspin/issues/228) Change accepted-action deadlines from hit time to release time so held movement cannot resume early during attacks, and report cooldown end separately.
- [#228](https://github.com/darkspinnet/darkspin/issues/228) Restore Essence Volley's homing projectile presentation and swept flight collision, preserving traveled distance and life steal as targets move.

### 2026-11-29

- [#227](https://github.com/darkspinnet/darkspin/issues/227) Stream snapshot trace history and retain only the requested capture window instead of allocating session-sized copies, reducing memory pressure in 32-bit launchers.
- [#227](https://github.com/darkspinnet/darkspin/issues/227) Start Arc Weld's authored animation instead of sending only its animation reset at release.
- [#225](https://github.com/darkspinnet/darkspin/issues/225) Restore Botanical Tunnelers' separate Burrow action so distant targets are approached with the authored digging, underground movement and emergence sequence instead of ordinary pursuit.
- [#225](https://github.com/darkspinnet/darkspin/issues/225) Give Gravity Storm its authored lift-and-slam control instead of conventional stun immunity and shortened captain durations.
- [#223](https://github.com/darkspinnet/darkspin/issues/223) Retain live mission membership when clients close during reconnect loading so later login attempts resume instead of falling into initial mission voting.
- [#223](https://github.com/darkspinnet/darkspin/issues/223) Let movement cancel an expired held basic-attack sequence when no attack resumes, preventing an indefinite movement lock.
- [#223](https://github.com/darkspinnet/darkspin/issues/223) Expire unused campaign launch handoffs once gameplay starts so a later Abort request leaves the mission instead of being ignored.
- [#222](https://github.com/darkspinnet/darkspin/issues/222) Commit elapsed party movement before raising horde fences so newly enabled collision cannot trap heroes at stale positions outside the arena.
- [#222](https://github.com/darkspinnet/darkspin/issues/222) Keep Core Extractor fire vents as indestructible passive hazards instead of damageable fixtures that display destroyed lids.
- [#222](https://github.com/darkspinnet/darkspin/issues/222) Stop Arcturus's turret controller from deleting turrets already retired by their death or the boss's death.
- [#222](https://github.com/darkspinnet/darkspin/issues/222) Apply Cryos charging enemies' authored movement multiplier and collision state, preserve mover progress, and restore normal movement when charges end.
- [#222](https://github.com/darkspinnet/darkspin/issues/222) Process Suppression Mechanoid homing rockets through the existing projectile collision and range checks.
- Preserve valid vanilla DNA rewards and use difficulty-based amounts only for missing/zero source challenge or failed calculations, halving the fallback baseline for destructibles and favoring lower rolls with rare large bonuses.
- Include the last four observed boss/captain fights in bug reports after leaving a mission, retaining bounded HP samples, scaling context, affixes and damage observations.
- [#221](https://github.com/darkspinnet/darkspin/issues/221) Record editor DNA charges, refunds, rejected saves and rollbacks in bug-report server logs, including balances and creature revisions.
- [#226](https://github.com/darkspinnet/darkspin/issues/226) Include web-map navigation components and approximate route-area keys such as A.1 in bug reports to identify locations for population tuning.
- [#226](https://github.com/darkspinnet/darkspin/issues/226) Increase mission 18-3's population target from 25 to 38 enemies per section for campaign and replay maps (50% rounded up).
- [#226](https://github.com/darkspinnet/darkspin/issues/226) Increase mission 18-4's population target from 25 to 38 enemies per section for campaign and replay maps (50% rounded up).
- [#226](https://github.com/darkspinnet/darkspin/issues/226) Restore Sabre Mantis's revival-ready effect on nearby recipients, including cleanup when the aura ends and restoration when rejoining.
- [#226](https://github.com/darkspinnet/darkspin/issues/226) Limit obstacle searches for fear and short NPC movement so a difficult flee destination cannot monopolize the shared gameplay lock.

### 2026-11-24

- [#219](https://github.com/darkspinnet/darkspin/issues/219) Keep co-op player records registered during Continue so the next mission's heroes retain their native owner.
- [#219](https://github.com/darkspinnet/darkspin/issues/219) Let Enrage target co-op allies and their pets, including its friendly cursor search, healing credit, and buff cleanup.
- [#219](https://github.com/darkspinnet/darkspin/issues/219) Give voluntarily dropped equipment to its collector instead of returning it to the original owner or rolling it across the party.
- [#219](https://github.com/darkspinnet/darkspin/issues/219) Apply the Mutation Agent progression gate to optional mission 1-1 hordes and fences while preserving the separate boss encounter.
- [#219](https://github.com/darkspinnet/darkspin/issues/219) Steer Affliction Bolt without repeatedly snapping its native position at each movement sample.
- [#218](https://github.com/darkspinnet/darkspin/issues/218) Restore Wraith's Desecrated Visage aura on its caster and remove it on death or hero changes.
- [#218](https://github.com/darkspinnet/darkspin/issues/218) Enable ambient elite spawning at the authored stage-dependent chances in default and existing campaign zone rules.

### 2026-11-22

- [#217](https://github.com/darkspinnet/darkspin/issues/217) Restore Lumin's Charge Field recipient visuals, including its Overdrive effect, and retire them when recipients leave the aura.
- [#217](https://github.com/darkspinnet/darkspin/issues/217) Use the correct attachment slot for SRS-42's Targeting Computer so its scanner effect can be removed without accumulating.

### 2026-11-19

- [#215](https://github.com/darkspinnet/darkspin/issues/215) Remove the guessed Infinity hazard circle that dealt 10% maximum-health damage on walkable ground.
- [#215](https://github.com/darkspinnet/darkspin/issues/215) Allow Affliction Bolt casts without an enemy target and synchronize its turning flight and elevated caster return between server and client.
- [#216](https://github.com/darkspinnet/darkspin/issues/216) Show Vex's Haste Field on its recipients and share its presentation with co-op players.
- [#216](https://github.com/darkspinnet/darkspin/issues/216) Stop Pterodyne's stealth approach and pending fear when damage removes its stealth.
- [#216](https://github.com/darkspinnet/darkspin/issues/216) Stop native movement and update cursor-facing for area basic attacks, and keep held targeted basics ahead of movement input.

### 2026-11-17

- Let players running DarkSpinner as administrator acknowledge the risk and remember their choice, with a reset in Config Advanced.
- [#213](https://github.com/darkspinnet/darkspin/issues/213) Stop sampled hero and enemy projectiles at authored map blockers.
- [#214](https://github.com/darkspinnet/darkspin/issues/214) Keep Herbipods in place during fear and let their attacks resume when targets return to range.
- [#214](https://github.com/darkspinnet/darkspin/issues/214) Prevent Merak's killing blow from spawning another Blazer.
- [#214](https://github.com/darkspinnet/darkspin/issues/214) Keep Astri defeated once the captain is killed.
- [#214](https://github.com/darkspinnet/darkspin/issues/214) Keep Affliction Bolt active for its authored flight duration and let it home back to its caster when it has no eligible enemy.

### 2026-11-15

- [#212](https://github.com/darkspinnet/darkspin/issues/212) Let Cannonators pursue into their melee attack range.
- [#212](https://github.com/darkspinnet/darkspin/issues/212) Keep dormant robots stationary until activation and wake Raytheoids when a visible hero damages them from outside aggro range.
- [#212](https://github.com/darkspinnet/darkspin/issues/212) Restrict Corruptor replay encounters to Perceptory on the final mission of each difficulty.
- [#212](https://github.com/darkspinnet/darkspin/issues/212) Send the controlling client a movement stop when Lumin starts a basic attack while moving.
- [#212](https://github.com/darkspinnet/darkspin/issues/212) Keep enemies at their current positions when they lose a stealthed hero instead of teleporting them home.

### 2026-11-13

- [#210](https://github.com/darkspinnet/darkspin/issues/210) Restore Orcus’s three-second basic melee cooldown.
- [#210](https://github.com/darkspinnet/darkspin/issues/210) Refresh movement and attack speed when Sporogenesis cleanses a slow.
- [#210](https://github.com/darkspinnet/darkspin/issues/210) Let Savage use Wild Charge toward the cursor without an enemy target.
- [#210](https://github.com/darkspinnet/darkspin/issues/210) Restore Savage’s Ally spawn and enrage animation timing and play a death animation when it is defeated.
- [#210](https://github.com/darkspinnet/darkspin/issues/210) Let Titan’s basic attack hit enemies whose bounds overlap its area.
- [#209](https://github.com/darkspinnet/darkspin/issues/209) Stop NPC pursuit when a hero enters Shadow Cloak and keep Ballistic Quadrakillers from turning during Virulent Vines.
- [#209](https://github.com/darkspinnet/darkspin/issues/209) Keep destroyed Cryos Ecostabilizers solid for current players and late joiners.
- [#208](https://github.com/darkspinnet/darkspin/issues/208) Make Cannonators close in for melee when their target is less than 8 units away and fire from 8 units or farther.
- [#207](https://github.com/darkspinnet/darkspin/issues/207) Let Char’s Fire Tempest Basic hit a selected enemy that moves away from the cursor before impact.
- [#206](https://github.com/darkspinnet/darkspin/issues/206) Keep Orion’s Lightspeed Haste stacks on one modifier and update active movement when his health-based speed changes.
- [#206](https://github.com/darkspinnet/darkspin/issues/206) Synchronize Titan’s attack stop with the controlling client and resolve his basic attack from his position at impact.
- [#206](https://github.com/darkspinnet/darkspin/issues/206) Resolve Ray Killer projectile hits as the rays travel.
- [#205](https://github.com/darkspinnet/darkspin/issues/205) Limit automatic Sync Snapshots to one capture per category per connection and 512 MiB of retained ZIPs.
- [#205](https://github.com/darkspinnet/darkspin/issues/205) Keep destroyed Warp Totem wreckage solid for current players and late joiners.
- [#204](https://github.com/darkspinnet/darkspin/issues/204) Fill the extra health capacity when Meditron’s Reconstruct applies Reinforced.

### 2026-11-11

- Open the selected server’s download folder from the Admin Panel’s Log, Bug, and Snapshot tabs and save diagnostic files without a leading underscore.
- [#203](https://github.com/darkspinnet/darkspin/issues/203) Use ordinary movement stops when NPCs finish walking or idle movement to reduce visible teleport snaps.
- [#203](https://github.com/darkspinnet/darkspin/issues/203) Give destructible DNA drops a nearby landing outside the hero’s pickup radius when terrain allows.
- [#203](https://github.com/darkspinnet/darkspin/issues/203) Let Char’s Fire Tempest pet look for targets again after an idle interval.
- [#202](https://github.com/darkspinnet/darkspin/issues/202) Let Herbipods and Isotronic Laser Units fire when their first attack shares a deadline with the end of their entrance.
- [#202](https://github.com/darkspinnet/darkspin/issues/202) Keep Shielded Grenadiers in their grenade stance while heroes stay in range and in front, and synchronize shield facing on setup.
- [#201](https://github.com/darkspinnet/darkspin/issues/201) Bound NPC behavior detour searches that can stall gameplay and exhaust the local connection queue.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Reduce gameplay stalls around active horde fences by reusing NPC movement routes and skipping gate routes that cannot improve an existing path.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Check inward horde gate contact while heroes are moving so they can enter without sending another movement command.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Restore Piercing Triped's ranked Thorn Nova projectile ring from build-103 ability data.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Remove teleport packets from normal Charging Brute and fear-movement arrivals and from Sentry Drone firing.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Make Dark Fiend bolts fire in the direction the creature is facing.
- [#200](https://github.com/darkspinnet/darkspin/issues/200) Keep Sync Snapshot deletion evidence scoped to the affected object and connection so unrelated movement traces no longer get reported as the cause.

### 2026-11-08

- Fix server startup by loading Field Medic's maximum-health grant from its authored build-103 Activate callback instead of a nonexistent Tick callback.
- [#199](https://github.com/darkspinnet/darkspin/issues/199) Initialize Pain Hounds with their scaled current and maximum health on the client before combat begins in campaign and Arena.
- Track hero sleep, stun, root, and silence by exact modifier handle so dispels and expiry preserve other active effects.
- Restore verified native root replacement and slow admission rules, preserving distinct casters while replacing their own prior slow instances.
- Run verified numeric Lua attribute grants with native additive, percentage, best, and clamp operations, deriving the health capacity bonus from the installed modifier.
- Track NPC sleep and roots and companion silence by exact modifier handle so expiry and dispels preserve surviving contributions.
- Reject immune transferred sleep before publication, restore its damage-wake behavior, and apply build-103 Unique replacement across party members.
- Reject immune Quantum State control effects before publishing their modifiers, and deliver accepted time-stop and transferred-debuff reactions immediately.
- Track stun, silence, and banish by exact modifier handle so removing one effect preserves other active contributions.
- Match build-103 time-stop admission and replacement rules, keeping Frozen presentation synchronized with dispels and surviving effects.
- Share closed horde fences across server navigation and restore authored inward gate traversal for heroes, enemies, and companions, including paths already in motion.
- Allow unrelated hero self buffs to coexist with independent stat grants, expiry, and cleanup, while preserving same-modifier replacement and stacking rules.
- Interrupt active laser beams immediately after additional accepted stun, banish, and silence applications, preserving beams when the new control effect is rejected.
- Keep verified Poison and Ruption Burn instances independent per NPC caster so overlapping applications retain their own damage and expiry.
- Validate incoming hero navigation placement before voluntary deployment, use bounded validated-position recovery when available, and publish the same arrival position to the server and client.
- Preserve trusted local control-panel sessions through loopback request validation, distinguish launcher-source rejections from account permission failures, and log local panel initialization failures.
- Prevent concurrent local profile initialization from failing on SQLite read-to-write lock upgrades by reserving write transactions before schema inspection while retaining concurrent WAL readers.
- Preserve existing dedicated TOML signing keys when the environment override is absent, retaining compatibility with automatically updated containers and including the legacy key file in backups.
- Upgrade both launcher frontends from Vue v3.5.39 to v3.5.45 and Vite v7.3.6 to v7.3.7 to fix renderer XSS and development-server security alerts, and update the legacy launcher's source-map-js to v1.2.2.
- Reduce the seeded chance of a Destructor ending on replay maps from 40% to 20%.
- Disable Server configuration controls until the local server is ready, refresh them automatically after startup, and prevent client preference lookups from reopening the profile database during initialization.
- Upgrade Darkspinner's source-map-js dependency from v1.2.1 to v1.2.2 to address a dependency security alert.
- Separate tooltip rounding from combat scaling, preserving fixed fractional hits and formatting tooltip minimums with build-103's nearest-even conversion.
- Preserve fractional damage through NPC difficulty, companion buffs, and area scaling so intermediate rounding cannot compound.
- Upgrade Echo from v4.15.3 to v4.16.3 to address dependency vulnerabilities, including default client-IP spoofing and proxy identity forwarding, with its required Go 1.26 and supporting dependency updates.
- Upgrade the PostgreSQL driver from pgx v5.7.6 to v5.9.2 to address three dependency security alerts.
- Protect account XML responses against browser script execution with an explicit XML content type, disabled MIME sniffing, and a sandboxed content policy.
- Expose Server Capacity in the local admin panel and authorize local Crogenitors as local server administrators without changing persisted roles or dedicated-server permissions.
- Track companion buffs and health bonuses by exact modifier handle so repeated or stale expiry cannot remove a surviving contribution.
- Preserve unrelated hero stat gains and signed penalties during modifier cleanup and rollback, and prevent retired effects from being restored after asynchronous failure.
- Share energy-vulnerability stacks across peers with one target owner and the native cap of two stacks, including cleanup on dispel, death, and zone shutdown.
- Store the server-wide player limit in the database, default new PostgreSQL settings to 100 and SQLite to 25, and let dedicated admins update the limit live from Admin Server.
- Derive dedicated mode from the host entry point, require deployment environment settings without a darkspin.toml fallback, and store local server settings in the database while retaining client preferences in TOML.
- Deliver Sleeping Cloud's authored new-action reaction for fresh admitted movement and committed character casts, retiring its field and owned sleep effects without releasing newer actions.
- Apply the laser controller's modifier-added reaction immediately when Psistorm silence is admitted, removing active beams while preserving the controller.
- Move bot matchmaking settings from TOML to the server database with fresh defaults, expose dedicated-server admin controls, and hide local Server settings for remote Crogenitors.
- Extend recipient duration scaling to Arboreal Might and additional verified slows, stuns, vulnerability, poison, and burning effects, preserving buff refreshes and damage tick cadence.
- Correct the boss chain-lightning shock's base duration from two to 2.5 seconds before recipient duration reductions.
- Rename Config's Multiplayer tab to Server, move Matchmaking into Server, and move Spore settings into General.
- [#198](https://github.com/darkspinnet/darkspin/issues/198) Restore Sage's Dendrone damage scaling from nearly flat damage to mirrored owner stats and a separate pet-damage bonus in campaign and Arena.
- Apply recipient duration reductions to verified timed silence and snare modifiers, keeping server expiry and client duration aligned with build-103's one-millisecond minimum.
- Release Stealther action reservations when cooldown or recovery scheduling fails so later attacks can resume.
- Correct hero damage, healing, and their tooltips from a primary-stat baseline of -1 to build-103's MagicNumbers baseline of 8, and preserve the owner's explicit damage baseline for Sentry Drone attacks.
- Change idle enemy walking from repeated position corrections to native waypoint movement, enabling authored idle speed and preserving interpolation between waypoint changes.
- Run Strafe and Small Strafe's original Lua callbacks for destination choice, movement reduction, arrival distance, and cleanup instead of duplicated Go behavior decisions.
- Include Orcus's active shield immunity in Lua sleep and silence admission and shared crowd-control checks, with independent expiry and renewal tracking.
- Honor Overdrive's silence immunity through the same live hero contribution lookup used for poison immunity.
- Resume interrupted NPC actions after live crowd-control removal instead of waiting for an obsolete expiry, and discard wakeups belonging to replaced actions.
- Release failed Arcturus launch actions and fence Polaris phase handoffs and rollback against stale continuations so encounter polling can recover.
- Release NPC pursuit reservations on slow-presentation or shield-ending failures and reject stale pursuit-to-attack handoffs.
- Use consistent live hostile-target checks for hero and companion attack selection, admission, and basic impacts, rejecting friendly, unpublished, or pending-birth targets.
- Let grounded companions pursue the next reachable enemy when a nearer target has no route ending within attack range.
- Keep NPC melee windups bound to their selected target and check moving heroes at their current simulated position when the hit lands.
- Preserve independently owned NPC slows through expiry and rollback, and allow stacking slows to apply freshly after their modifier is cleansed.
- Retire accepted aura modifiers and their callbacks when NPC cleanses remove crowd control, keeping server status and client modifier removal together.
- Deliver environmental damage to Sleeping Cloud's authored callback and cage/stealth reactions, including live clouds retained after their caster disconnects.
- Change grounded companion follow and pursuit from straight-line server movement to navigation routes with path-based travel timing and authoritative arrival positions.
- Include the blocking scenery marker, navigation footprint, and collision bounds in rejected movement diagnostics to help identify deployment lockups.
- Use Sleeping Cloud and Psistorm's authored modifier admission callbacks with current NPC immunity contributions and game mode, including direct and aura-granted Unstoppable.
- Run Sleeping Cloud's authored damage callback and track sleep per modifier so overlapping clouds and rejected applications cannot clear or borrow another cloud's sleep.
- Run campaign Psistorm's authored aura callbacks with retained target state, preserving rejected silence requests until targets leave and keeping overlapping fields' silence independent.
- Preserve accepted aura fields when an unrelated ability command is rejected.
- Restore Omicron's approach toward distant targets and remove its unsupported five-second retreat pause.
- Allow derived mutation agents to inherit wandering from their authored passive and combat behavior definitions.
- Run the tutorial boss teleporter's authored entry callback with retained Lua state and current player control before accepting travel.
- [#197](https://github.com/darkspinnet/darkspin/issues/197) Restore Orion's missing right blaster with a Fang redirect from its broken mesh reference to the matching installed mesh.
- [#196](https://github.com/darkspinnet/darkspin/issues/196) Preserve lethal piercing-projectile death updates instead of losing them when death cancels the projectile, and reject defeated heroes' ability casts.
- [#196](https://github.com/darkspinnet/darkspin/issues/196) Remove Mirror Beetle copies when their original dies by linking them to the existing owner-death cleanup.
- [#196](https://github.com/darkspinnet/darkspin/issues/196) Change Ray Killer attacks from a fixed seven-ray fan to one ray per eligible target in range.
- [#196](https://github.com/darkspinnet/darkspin/issues/196) Include enemy bounding spheres in Meteor Strike's area targeting instead of requiring their centers to be inside the blast.
- [#196](https://github.com/darkspinnet/darkspin/issues/196) Remove unsupported Arcturus visibility changes during flight so its native launch animation controls presentation.
- [#195](https://github.com/darkspinnet/darkspin/issues/195) Preserve Polaris's selected projectile attack through stun and pursuit recovery, and release failed attacks instead of leaving the boss stuck.
- [#195](https://github.com/darkspinnet/darkspin/issues/195) Send native hero teleports for Teleport Gun instead of updating only the displayed object fields.
- [#195](https://github.com/darkspinnet/darkspin/issues/195) Include actor footprints in Sprout's range check and honor authored pursuit instead of repeatedly rejecting valid edge-of-range attacks.
- [#195](https://github.com/darkspinnet/darkspin/issues/195) Move launcher log writes off gameplay dispatch, with bounded buffering and report/shutdown flushes, to prevent slow disk writes from stalling combat.
- [#194](https://github.com/darkspinnet/darkspin/issues/194) Restore administrator command access by default for local play; only dedicated servers require an account status above 250.
- [#194](https://github.com/darkspinnet/darkspin/issues/194) Restore Temporal Siphon's authored base cooldown and power cost instead of allowing repeated free casts.
- [#194](https://github.com/darkspinnet/darkspin/issues/194) Synchronize Orion's health-based movement and attack haste with the client and teammates, preserving it through temporary slow updates.
- [#194](https://github.com/darkspinnet/darkspin/issues/194) Restore Pain Hounds' owner-primary-stat damage scaling and separate pet-damage bonus in campaign and Arena.
- [#193](https://github.com/darkspinnet/darkspin/issues/193) Keep Sentry Drone stationary through its full firing release instead of resuming owner-follow at projectile launch.
- [#193](https://github.com/darkspinnet/darkspin/issues/193) Correct Swift Slasher wander movement from premature one-second advances and hero-follow goals to elapsed-time movement along retained wander destinations, with authored ranked durations.

### 2026-11-07

- Change randomized replay endings from mission-number selection to a seeded 40% chance of the destination planet's Destructor without pre-waves and a 60% chance of a captain.
- Skip captain pre-waves when a Destructor is selected, including Apocalypse 17-4 Polaris and randomized replays, and start its normal cinematic and introduction immediately.
- Fix scenario login tokens to use the account's current credential revision so newly created administrator profiles can authenticate.
- Add native-input command regression scenarios with isolated admin fixtures, fresh reply and gameplay-effect checks, diagnostic artifact checks, and explicit gaps for unobserved native commands.
- [#192](https://github.com/darkspinnet/darkspin/issues/192) Restore owner-stat scaling for Char's Elemental Guardian attacks and Enrage in campaign and Arena.
- [#192](https://github.com/darkspinnet/darkspin/issues/192) Apply Undermind burn damage with its authored Mind coefficient and mission difficulty scaling.
- [#192](https://github.com/darkspinnet/darkspin/issues/192) Play Reparatrons' authored wake-up animation before combat begins.
- [#192](https://github.com/darkspinnet/darkspin/issues/192) Enable immediate homing for Polaris's missiles and resolve their hits along the tracked flight instead of the initial straight-line timer.
- [#192](https://github.com/darkspinnet/darkspin/issues/192) Prevent objective scripts from exhausting their memory allowance merely by handling repeated events.
- Process queued gameplay commands before recurring world updates and NPC recovery, and explain administrator-access or missing-mission failures for in-game commands.
- [#191](https://github.com/darkspinnet/darkspin/issues/191) Preserve Arcturus turret controllers through hero death, retire their effects on session teardown, and correct turret entrance timing, grounded collision, opposing beams, and initial Scarab spawn delay.
- [#191](https://github.com/darkspinnet/darkspin/issues/191) Preserve TwinLaser effect ownership through hero death so scheduled cleanup removes the boss's beam effects.
- [#191](https://github.com/darkspinnet/darkspin/issues/191) Restore Meditron's targeted basic-attack homing and Sentry Drone's owner-stat, pet-bonus, and Overdrive damage scaling.
- [#191](https://github.com/darkspinnet/darkspin/issues/191) Remove self-detonated Exploder Scarabs after 100 ms instead of retaining spent bombs for about 15 seconds.
- Let newly eligible higher-priority NPC idle behaviors interrupt active idle movement with cleanup before replacement.
- Execute authored FollowStrafe through TargetTooFar, including Scaldron Copter's approach, with separate cooldowns and attack-range interruption.
- Correct NPC strafing from object-follow goals to exact lateral goals while facing the target.
- Fix a server compilation error in NPC idle animation pause timing.
- Dispatch authored NPC combat-idle and passive movement through resolved AI definitions, with separate conditional cooldowns and cleanup when attacks, death, resurrection, or disconnects interrupt movement.
- Show Horde Incoming on campaign horde entry and immediately between waves, and Horde Defeated when the encounter completes and its fences open.
- Set static campaign 2-4's four horde waves to explicit Strafing Drakon, Arachno Striker, Chrono Striker, and Magnetic Master rosters, with one Mutation Agent on the final wave.
- Set static campaign 2-3 horde waves to 6 Robo-bombers, then 2 Raytheoids, then 4 Robo-bombers and 4 Sting Raiders with one Mutation Agent.
- Set static campaign 2-1 horde waves to 6, 6, and 8 Dynospheres, then 6 Dynospheres with one Mending Tanglid and one Mutation Agent.
- Reduce horde lieutenant allowance to a 30% chance per wave with a maximum of one, configurable separately from ordinary map population in zone rules.
- Keep campaign Mutation Agent encounters at four waves by default; replays use two waves with seeded 80% third-wave and conditional 50% fourth-wave chances, spawning the agent on the final wave.
- Increase the default initial boss add count from 2 to 4.
- Lower the default Mutation Agent minimum chain level from 7 to 4 (1-4).
- Increase the default zone population from 15 to 25 enemies per section.
- Move admin-panel remote diagnostic downloads from darkspin/bugs/server-downloads to darkspin/downloads, grouped in stable server folders without random suffixes.
- [#190](https://github.com/darkspinnet/darkspin/issues/190) Prevent catalyst moves, drops, and pickups from leaving Health or Power above reduced capacity and disconnecting the client.
- [#190](https://github.com/darkspinnet/darkspin/issues/190) Fix Proximity Mine placement failing when pursuit used a timestamp older than its admitted movement state.
- [#190](https://github.com/darkspinnet/darkspin/issues/190) Preserve Haster's death animation when a queued attack would otherwise overwrite it.
- [#190](https://github.com/darkspinnet/darkspin/issues/190) Resolve mission-item Create Detail requests against collected mission loot and preserve their detail status through checkpoints and reward claims.
- Move gameplay tuning from blanket Server Rules controls to server-embedded JSON defaults with separate campaign and replay mission overrides and checkpointed zone rules.
- Reduce the default pause between horde waves from 1500 ms to 500 ms.
- Clear defeated mobs' combat statuses and remove their active status modifiers across all co-op players, including Electro Swath's reduced healing and stun effects, while preserving corpse and resurrection lifecycles.
- Extend launcher campaign progress from the first 24 missions to all 72, displaying Invasion as 7-1 onward and Apocalypse as 13-1 onward with the correct planet names.
- Stagger campaign player and AI Companion beam-in by group slot at 200 ms intervals, keeping heroes hidden and protected until their entry.

### 2026-11-06

- Make replay endings use the randomized destination planet's difficulty-appropriate destructor or Corruptor on x-4 missions and the destination map's captain otherwise.
- Require a captain at every non-x-4 static campaign ending and the planet's destructor or Corruptor at every x-4 ending.
- Correct 11-4's first-clear boss from the Rezzer captain to rank-two Nashira.
- [#189](https://github.com/darkspinnet/darkspin/issues/189) Keep Nashira's two-duplicate limit across hero deaths and concurrent co-op attacks, and initialize Shadow Toss lob motion.
- [#189](https://github.com/darkspinnet/darkspin/issues/189) Preserve NPC combat targets and combat movement speed when charge or stealth state changes.
- [#189](https://github.com/darkspinnet/darkspin/issues/189) Scatter equipment and catalysts around their source, reserve in-flight landing positions, and allow floor projection from elevated drop sources.
- [#189](https://github.com/darkspinnet/darkspin/issues/189) Match DNA amount randomization to build 103's continuous random range.
- [#188](https://github.com/darkspinnet/darkspin/issues/188) Repair eligible Cyber corpses without requiring a physics-catalog entry, and include Mending Tanglid captains in fleeing behavior.
- [#188](https://github.com/darkspinnet/darkspin/issues/188) Restore Savage Ally stat scaling and apply PetDamage as a separate bonus for attacks and Charge.
- [#188](https://github.com/darkspinnet/darkspin/issues/188) Restrict destructor encounters to x-4 missions and preserve Carrion Maw's primary melee reach.
- [#188](https://github.com/darkspinnet/darkspin/issues/188) Publish Ghostly aura shaders on entry and exit, and clear stale combat stopping distances during drone orbits.
- [#185](https://github.com/darkspinnet/darkspin/issues/185) Keep one Mutation Agent sphere visible when it switches between idle and firing.
- [#186](https://github.com/darkspinnet/darkspin/issues/186) Prevent a client crash when continuing a campaign with an AI Companion in a slot vacated by a player.
- [#184](https://github.com/darkspinnet/darkspin/issues/184) Refill Health and Power to their catalyst-adjusted maximums when continuing a campaign, and restore Power on damaging hits with Power Leech.
- [#184](https://github.com/darkspinnet/darkspin/issues/184) Refresh Suppression from proximity and publish the Strangling Briars slow when each pulse lands.
- [#184](https://github.com/darkspinnet/darkspin/issues/184) Keep Blastopod missiles alive until contact or range exhaustion, and stop Ghostly Tracker charges without a teleport.
- [#184](https://github.com/darkspinnet/darkspin/issues/184) Update Invincitron's orbit without restarting its mover each step, and restore the authored Sentry Drone Laser muzzle effect.

### 2026-11-05

- [#183](https://github.com/darkspinnet/darkspin/issues/183) Move remote server maintenance notices into the yellow Server status, with details on hover or keyboard focus.
- Let Omicron release its cage and retreat after taking enough direct damage, and have its repair drone orbit while healing.
- [#182](https://github.com/darkspinnet/darkspin/issues/182) Let Tree of Life heal nearby players and AI Companions in either direction by treating members of the same campaign party as allies.
- [#180](https://github.com/darkspinnet/darkspin/issues/180) Fix Frigid Caverns loading when Toxic Fungus must be removed from a teleporter without spawning a replacement.
- Make campaign AI Companions target the enemy holding a teammate in a cage so they can free them through combat.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Swap Mutation Agent models only when the firing model starts or stops, removing the outgoing model first.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Let Invincitron's drone interpolate ordinary orbit movement and face along its path.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Let Nomad Shielders lower their shield and reposition when a target leaves attack range.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Randomize ordinary elite affixes across the eligible pool for the mission difficulty.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Show the gold Crogenitor Archive Obelisk medal in the Objectives Log as soon as it is earned.
- [#181](https://github.com/darkspinnet/darkspin/issues/181) Resolve Raytheoid laser damage as the projectile passes through each target.

### 2026-11-04

- Compress completed daily server logs into ZIPs available from the Control Panel, with seven-day retention.
- Raise Control Panel diagnostic downloads from 64 MiB to 256 MiB and stream files from the server.
- [#176](https://github.com/darkspinnet/darkspin/issues/176) Fix Meditron's Sentry Drone tooltip damage growing on repeated refreshes while preserving pet-damage bonuses.
- [#176](https://github.com/darkspinnet/darkspin/issues/176) Interrupt existing hero attacks and channels when sleep begins, apply the sleep modifier after movement corrections, and prevent delayed toss release from resetting the sleeping hero's animation.
- [#176](https://github.com/darkspinnet/darkspin/issues/176) Synchronize Meditron's Sentry Drone firing pose with its projectile origin and hold that pose through the shot's windup.
- [#176](https://github.com/darkspinnet/darkspin/issues/176) Match Invincitron drone movement speed to its orbit, publish orbit poses, and keep laser targeting from replacing its movement goal.
- [#176](https://github.com/darkspinnet/darkspin/issues/176) Add Mutation Agent firing-model effects after the authored windup and restore the idle model when the beam ends.

### 2026-11-03

- [#174](https://github.com/darkspinnet/darkspin/issues/174) Resume Pterodyne melee pursuit after its scare recovery while keeping Stealth Attack on its separate cooldown.
- [#174](https://github.com/darkspinnet/darkspin/issues/174) Validate Vampiric Lurcher jump landings without requiring a straight walking corridor, preventing repeated stationary jump cycles around ground-path bends.
- [#174](https://github.com/darkspinnet/darkspin/issues/174) Publish Ghostly Tracker's charge speed and disabled repulsion to the client and restore them on completion or cancellation, including interrupted Shade Drifter charges.
- [#175](https://github.com/darkspinnet/darkspin/issues/175) Resolve Arachno Terror's homing fear projectile against travelled collision segments and its range limit instead of moving the hit-check endpoint to the hero's current position.
- Show a chat explanation and log the technical error when a Sync Snapshot command fails unexpectedly instead of returning a silent command error.
- Disable Darwin amd64 and arm64 builds for unstable artifacts.
- [#173](https://github.com/darkspinnet/darkspin/issues/173) Validate NPC pursuit before publishing movement and back off blocked routes instead of repeatedly restarting the chase; include blocked-route and melee-miss details in server snapshots.
- Remove the embedded Go runtime from Fang and move scenario control and remote `/bug` ZIP collection into Darkspinner to free client address space, including capture support in detached game supervisors without a launcher window or local server.
- Reduce Fang's always-mapped mod path storage by roughly 16 MiB and avoid temporary heap copies for common diagnostic packet formatting, received application messages and single-buffer Winsock captures.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Refresh NPC silence through existing modifier updates instead of repeated creation packets.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Resolve Blastopod rocket damage against travelled homing segments instead of a fixed launch-to-target timer.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Preserve Dashing Brute charge progress when redirecting toward a moving target.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Match Skar Beta and Gamma template names to their authored variants so Beta has Soul Link and Gamma has Phantom Charge.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Prevent resurrection sources from reviving Sau the Electrocutioner after his defeat.
- [#171](https://github.com/darkspinnet/darkspin/issues/171) Replace Healing Sprite ground-style follow with authored short flying steering goals at 200 ms intervals, preserving its healing pause.
- Group Feature actions into separate sections, align new and repeated password fields on one row, and remove the password-session explanation.
- [#169](https://github.com/darkspinnet/darkspin/issues/169) Recover restart/update admission after stable startup under older dedicated supervisors that cannot publish maintenance outcomes, while preserving manual maintenance holds and current supervisor validation.
- Accept build 103's bit-31 item-detail identifiers so Create Detail requests resolve owned parts instead of failing with part not found.
- Log credential-free account HTTP request and response-delivery metadata to diagnose login callback timeouts after successful authentication.
- Write dedicated server and supervisor output to UTC daily files under darkspin/logs/logs, retaining seven daily logs and expiring trace and bug artifacts after seven days at startup and midnight.
- Read the latest daily server log directly with mage deployment:logs instead of Docker console logs.
- Add remote Crogenitor password changes to Feature with current password verification, matching new-password fields, and an option to save the new password in the launcher.
- Move local and remote Crogenitor deletion from Actions into the control panel Feature tab, preserving confirmation and Shift-based local connection deletion.
- Refresh retained maintenance banners after closing the control panel so reopened servers clear the warning and stale launch blocking automatically.
- Keep PLAY REMOTE disabled with a STARTING label from the launch request until client startup completes, preventing a brief misleading re-enable before running controls appear.
- [#170](https://github.com/darkspinnet/darkspin/issues/170) Add a control-panel close button and open Manage by default when entering Admin.
- [#170](https://github.com/darkspinnet/darkspin/issues/170) Separate Diagnostic snapshots from bugs and logs, with newest-first ordering and date-based pagination.
- [#170](https://github.com/darkspinnet/darkspin/issues/170) Add audited administrator editing of user status and Allow IP, with rank protection, credential revocation, and gameplay disconnection.
- [#170](https://github.com/darkspinnet/darkspin/issues/170) Enable manual update checks from the configured bootstrap source without requiring a supervisor-managed server, and show unsupported checks explicitly.
    - [#169](https://github.com/darkspinnet/darkspin/issues/169) Show remote server Maintenance status and its reason in the launcher before starting the client, block player launches while maintenance is active, and keep administrator panel access available.
    - [#169](https://github.com/darkspinnet/darkspin/issues/169) Show maintenance login-rejection details when the server includes a deadline, with a translated fallback when no maintenance reason is supplied.
- [#169](https://github.com/darkspinnet/darkspin/issues/169) Preserve server login-rejection details across interleaved TCP connections and identify launcher-requested login exits instead of reporting an unknown diagnosis.

### 2026-11-02

- Widen the Manage update card and adapt status cards to narrow panels so update-check status remains readable beside its button.
- [#165](https://github.com/darkspinnet/darkspin/issues/165) Prevent delayed recovery of older commands from canceling Quantum Superposition or resetting newer accepted abilities and movement.
- [#163](https://github.com/darkspinnet/darkspin/issues/163) Include native exception reports and minidumps created or changed since client launch in automatic crash ZIPs, preserving ordinary logs when a native report is unavailable.
- [#162](https://github.com/darkspinnet/darkspin/issues/162) Reduce campaign NPC polling allocations by filtering hazard sources before copying and using compact security, combat-presence, and AI-target snapshots.
- [#162](https://github.com/darkspinnet/darkspin/issues/162) Fix raised projectile-burst turn goals affecting Webbed Lightning and Ghost Form modifier cleanup during command rejection and recovery.

### 2026-11-01

- [#159](https://github.com/darkspinnet/darkspin/issues/159) Include the largest free virtual-memory region and free-region count in client crash traces to help investigate editor resource-loading failures.
- Limit remote /bug and /b server captures to one every two minutes across players, preserving client-side reports and replying when host capture is skipped by the cooldown.
- [#153](https://github.com/darkspinnet/darkspin/issues/153) [#158](https://github.com/darkspinnet/darkspin/issues/158) Include the free first PvE squad in saved and transmitted unlock counts so buying a stat upgrade no longer locks every squad and its heroes.
- Add dedicated-server darkrun db user swap to atomically exchange a deleted and active Crogenitor's names before recovery.
- Add dedicated-server emergency recovery through darkrun db user undelete, with name-collision protection, launch credentials bound to the original account, and Compose recovery instructions.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Save remote /bug reports in the player's local bugs folder while retaining host diagnostics.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Complete deferred party departure after leaving a game so later invitations do not retain stale membership.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Keep passive fire vents visible and indestructible instead of exploding and disappearing when attacked.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Keep Cryos cave Toxic Fungus fixtures off the boss teleporter pad while preserving the selected map layout.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Reject queued basic attacks before stun, sleep, or cage control cancels their retry, preventing heroes from remaining unable to attack.
- [#155](https://github.com/darkspinnet/darkspin/issues/155) Apply Kinetic Wave's authored damage bonus to non-minion and elite targets at both upgraded ranks.
- [#154](https://github.com/darkspinnet/darkspin/issues/154) Announce newly joined AI companions to every teammate before their heroes appear, preventing a missing-player crash after matchmaking.
- Automatically save diagnostic ZIPs after client crashes and login failures, and show a launcher popup with GitHub/Discord reporting directions and links to the saved archives.
- Add xilit42 to the credits with a link to their GitHub profile.
- [#153](https://github.com/darkspinnet/darkspin/issues/153) Avoid DLL teardown when closing a failed login and log upgrade requests with before/after account progression and roster counts to investigate heroes locking after purchases.
- [#152](https://github.com/darkspinnet/darkspin/issues/152) Capture catalyst HUD Flash values and createGrid arguments when the native null-interface crash recurs to help diagnose shared campaign launch failures.

### 2026-10-31

- Add Flameskid to the credits with a link to their GitHub profile.
- [#150](https://github.com/darkspinnet/darkspin/issues/150) Prevent sign-in crashes with saved offline friends by sending their Blaze identities and presence before friends-list replies and additions.
- Add circled question-mark indicators with short hover and keyboard-focus explanations for launcher configuration options.
- [#151](https://github.com/darkspinnet/darkspin/issues/151) Make Syndrome Shift cleanse nearby heroes, including its caster, of burns, poisons, and other debuffs even when those effects cannot be transferred to enemies.
- [#151](https://github.com/darkspinnet/darkspin/issues/151) Exclude minion NPCs from resurrection auras and reject resurrection from stale minion modifier state.
- [#151](https://github.com/darkspinnet/darkspin/issues/151) Keep passive Cryos geyser cracks as persistent hazards instead of applying generic destructible explosions, including when restoring a mission.
- Keep English first in both language dropdowns, with other installed game languages ordered by their display names.
- Split Config General language selection into independently saved Launcher Language and In-Game Language dropdowns, updating launcher text immediately and preserving the previous shared choice when creating the launcher preference.
- Translate the in-game Insane Grass option through the selected game language instead of leaving its caption in English.
- More UI Scaling improvements
- Default chat to Lobby across ship rooms and gameplay, and deliver Lobby messages to all online players regardless of their current room or match.
- Improvements to user creation on remote, namely better error responses
- Populate all launcher and added in-game text with draft German, French, Polish, and Russian translations for native-speaker review, preserving message keys and formatting placeholders.
- Preserve the client area's dimensions when removing or restoring the borderless window frame.
- Add per-client Native UI Scale, screen size, and borderless options to Lua scenarios with an Arsenal/editor capture scenario.
- Save Native UI Scale changes for the next game launch while keeping the running game's scale unchanged.
- [#148](https://github.com/darkspinnet/darkspin/issues/148) Keep Arsenal hero picking aligned with the physical mouse position at enlarged Native UI Scale so hero action menus open normally.
- Include the live Crogenitor level and hero activation credits in Arsenal bug snapshots.
- Move Auto Patch and Auto Play into Config Advanced, migrate their preferences into darkspin.toml, and auto-launch the last selected Local, Remote, or Modded Crogenitor once ready.
- Preserve each accepted melee attack's facing through teleport and release-pose cleanup so its scheduled hit can complete.
- Retire healing-reduction ownership when its modifier is purged so later basic attacks can apply the effect again.
- Keep surviving boss NPCs damageable after developer victory completes their encounter.
- Retire gameplay connections when their authenticated user disappears instead of repeatedly failing resource polls.
- Fix a black launcher window at startup by initializing the selected local Crogenitor before registering its selection watcher.
- Defer desktop local login/server startup when reopening with a saved Remote Crogenitor, start services on local selection or creation, and stop idle local services before remote launches; browser mode keeps its existing shared listener and local server running.
- Revamp launcher UI, simplifying it
- Render embedded HTML at the selected UI scale with native page zoom for sharper text while preserving nested layouts and mouse input.
- Apply saved Borderless Mode changes on the next game launch instead of immediately, and label the option as requiring a restart.
- Add a Native UI Scale slider from 100% to 300% in in-game Graphics settings for native controls, embedded HTML pages, and the portrait context menu, while preserving other Scaleform sizing.
- Replace each Crogenitor Delete button with a disabled-during-game Actions menu offering Delete and a confirmed 720p windowed display reset.
- Start newly created Crogenitors at the primary desktop resolution and refresh rate with high graphics, antialiasing, spotlight shadows, borderless mode, and taskbar overlay enabled.
- Switch the launcher's active Crogenitor to a newly created profile as soon as creation succeeds.

### 2026-10-30

- Populate each campaign mission's Results panel with build-103 player-slot kills, damage and healing counters instead of zeroes.
- Move the game window to the desktop origin after enabling borderless mode and removing its decorations.
- Use noun-authored aggro ranges for combat pets and drones in campaign and PvP, including acquisition, pursuit and target retention while their owner moves.
- Correct Auto Turret's firing reach from its 4-unit placement range to its authored 10-unit laser range, bounded separately by its 12-unit aggro range.
- Raise Sage's Dendrone target acquisition from the shared 10-unit companion radius to its authored 18-unit aggro range in campaign and PvP.
- Keep the first-play prologue and tutorial introduction playing when Fang's in-game cinematic skip is enabled.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Start Mutation Agent encounters on the first 2-3 run by moving the completed-progression threshold from 7 to 6.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Let Lightning Juggernauts pursue and use Smash while Charge cools down instead of waiting motionless for the next charge.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Scale Seraph-XS Alpha's Attractor Bomb and Auto Turret health from the casting hero instead of treating their authored fractional health as literal points.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Restore Attractor Bomb's build-103 twelve-second cooldown.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Remove defeated Split Beetle decoys immediately with their authored smoke effect while retaining the real beetle's corpse.
- [#146](https://github.com/darkspinnet/darkspin/issues/146) Keep Invincitron's untargetable drone immune to ordinary damage while preserving owner-driven cleanup.
- [#145](https://github.com/darkspinnet/darkspin/issues/145) Keep Plasma Column active across squad members by validating its timed-area run against the casting hero instead of the passive provider.
- [#145](https://github.com/darkspinnet/darkspin/issues/145) Restore the authored Fragmented Peak fire vents through the selected Infinity 4 combat fixture layout.
- Keep injured campaign co-op AI bots inside a nearby Tree of Life until healed, except when a ranged attacker is damaging them from beyond their attack reach.
- Raise the PvP DNA base from 1 to 10 per crogenitor level, halve losses, 1v1, and sub-three-minute matches, and keep the 2v2 winner bonus.
- Spread co-op AI bots across reachable nearby positions and vary their enemy targets when several are close, while preserving urgent ally defense.
- Let campaign matchmaking add 1–3 AI players from the launcher setting, and fill unranked PvP or campaign queues immediately for a lone online player or after 30 seconds when others are online.
- Give campaign co-op AI the earliest unused unlocked PvE squad with a usable melee hero, carrying its saved equipment and appearance, and retain generated bots as fallback.
- Regenerate living inactive Arena squad members by 1% of maximum power per second up to 50% power for players and AI bots.
- Add new AI bot options

### 2026-10-29

- Rebuild Fang native feature packages when shared headers change to prevent stale cgo objects and missing hook symbols during incremental builds.
- Include named build-103 binding and hook installation failures in Fang bug diagnostics, and roll back incomplete shop and zoom hook installation.
- Refresh the display-only login fields after timeline reconstruction so the selected username and masked placeholder remain visible while connecting.
- Populate the display-only game login form with the selected account and a masked placeholder password, while disabling manual and remembered-password submission during token login.
- Show the automatic-login processing indicator immediately instead of waiting through its one-second fade, and preserve it when delayed authentication begins.
- Keep launcher token login in the native processing state and extend login-service readiness from 5 to 30 seconds for slower connections.
- Close failed automatic logins and show a persistent Darkspinner error dialog with server-provided public rejection reasons when available.
- [#144](https://github.com/darkspinnet/darkspin/issues/144) Restore passive Cryos geyser hole scenery without reintroducing damageable health.
- [#144](https://github.com/darkspinnet/darkspin/issues/144) Retire Voltroid discharge beams at their authored release boundary and on death instead of leaving untracked looping beams.
- [#144](https://github.com/darkspinnet/darkspin/issues/144) Use authored health catalyst scaling and refresh native squad health and power capacities after catalyst pickup, rearrangement and removal.
- [#144](https://github.com/darkspinnet/darkspin/issues/144) Correct Mechanoid suppression from a 10-unit generic silence to its authored 2-unit aura, modifier and refresh timing.
- [#144](https://github.com/darkspinnet/darkspin/issues/144) Extend Syndrome Shift to cleanse and transfer Nomad slow debuffs with their captured duration and speed effects.
- Correct Corruptor's first-stage portal snapshot and polling so second-stage entry honors the corpse, portal-clear and exit waits.
- Restore Corruptor's final death job, timed minion immobilization and ordered cleanup, verified with matching co-op actor packets.
- Restore all three directly spawned Corruptor second-stage variants' authored entrance and five-phase attacks, including Twin Laser, with matching co-op delivery.
- Restore Trip Mine's authored warnings, three-missile salvos, projectile flight and co-op hit feedback.
- Add owned Droid scenario spawning with authored untargetability, healing and owner cleanup, verified on both co-op clients.
- Restore all four Cryos geyser nouns' authored warning, spout timing and flat damage, with living passives and death activation only for blocked geysers.
- Restore Peaceful Inhabitant's Bite by resolving its exact authored ability reference.
- Restore Silence Field's overlapping aura, exact exit cleanup and source destruction behavior on both co-op clients.
- Deliver plasma-pool burn creation, stationary damage and exit cleanup once to both co-op clients.
- Prevent ordinary ability modifiers from being misidentified as NPC affixes while preserving actual affix metadata.
- Restore Exploding Egg's delayed poison, original-source tick timing, same-instance refresh and recipient-death cleanup.
- Restore authored Drainer, Stealther and Cryos Poison behavior for 66 showcase noun aliases while preserving their own classes, ranks and attributes.
- Let Drainer melee pursuit resume after its drain channel instead of repeatedly rejecting the secondary attack.
- Restore Critter's Bite and Gunner's four-projectile BurstShot with their authored timing and effects.
- Restore all three NomadSpecialFour ranks' distance-selected throws, close attacks, cages, poison pools and jump continuations.
- Replace Cryos Plasma Add's generic melee with its authored moving plasma walls, retained segments and refreshed burn cadence across all three ranks.
- Start Reactive Plasma Sentinel pets' attacks after their published birth so summoned pets attack on both co-op clients.
- Deliver Concussive Orbit's impact and stun, Scaldron's continuing cast animations and remote hero hit feedback to the observing co-op player.
- Prevent duplicate fixture destruction, NPC self-death and area-kill presentation by giving each transition one packet publication owner.
- Restore instrument destruction damage and surviving targets' native knockback jumps, including navigation clipping, landing and recovery.
- Restore both Cryos mushroom nouns' living poison aura, authored poison cadence and immediate death cleanup instead of a fabricated damaging dead cloud.
- Detect moving heroes inside hazard volumes and deliver factory vent damage feedback to co-op observers.
- Restore factory light destruction, delayed Mutation Agent egg damage and deletion, and Exploding Tree's delayed three-second Fear with retained dead graphics.
- Add controlled destructible scenario spawning and admit the seven tutorial actors' authored kits to co-op audit scenarios without enabling the tutorial director.
- Prevent queued co-op updates from being replayed by overlapping responses or multiple application frames.
- Publish The Corruptor's summoned enemies once, before their first actions and incoming damage, with matching delivery to both co-op clients.
- Deliver Gravitic Stabilizer projectile slow modifiers after projectile creation on both co-op clients.

### 2026-10-28

- Restore Lightning Pet's Lightning Cage casts by admitting the zero-damage control channel without requiring attack damage, verified for higher pet ranks and summons from all three NomadPets variants in co-op.
- Reuse co-op pairs across NPC scenario batches with hero restoration, AI-off retirement, paired final hero observations, and separate noun-case and client-pair totals.
- [#143](https://github.com/darkspinnet/darkspin/issues/143) Keep noncombatant Cryos geysers and factory vents out of damageable fixture spawning while retaining their automatic hazard cycles.
- [#143](https://github.com/darkspinnet/darkspin/issues/143) Restore the authored Cryos stalagmite destruction effect and 0.2-second removal instead of generic explosions and creature death animations.
- [#143](https://github.com/darkspinnet/darkspin/issues/143) Restore squad health as well as power when continuing into the next chained mission.
- Restore missing NPC boss attacks, agent summons, support casts and passive effects, with authored higher-rank timing, reach and projectiles.
- Resolve NPC summons and duplicates from their own class profiles, preserve current versus maximum health, and apply authored pet attribute mirroring.
- Add Server Rules controls for enemy rosters, ordinary agents, ambient elites, boss selection, and summon and fixture health scaling.
- Preserve consumed NPC resurrection, shield and turtle triggers across checkpoint restores and automatically rebuild outdated content caches before server startup.
- Complete recovered BabyMortar, CreatureX, Stagnant and VerdanthBossTest kits for direct noun spawning.
- Restore NPC reactivation and support retreats, resume saved drone movement, and apply NPC area slows to heroes and companion movement with timed expiry.
- Correct Haunt and LightningPet channel timestamps, retain pets' startup persistence rank, and clear slowing effects and movement on recipient death.
- Reject unsupported enemy population rule versions before merging older launcher settings.
- Remove the saved-password status area below the Remote Crogenitor card.
- Replace the remote profile's Check Connection button with a small refresh icon below the Crogenitor portrait.
- Move remote server availability and shortened version into the Server row, highlight incompatible versions in red, and show full client/server versions on hover.
- Add a co-op batch scenario for all 95 castable hero abilities using hero swaps, controlled enemy restoration, cooldown resets, and caster/observer packet evidence.
- Preserve mission defense conversion during scenario hero swaps so defense-scaled basic attacks remain castable.
- Make Arc Weld hit an explicitly selected hostile target even when it is idle or attacking a co-op teammate.
- Sweep 257 recovered NPC noun variants and 33 secondary actions across four co-op pairs on one scenario server, with restored heroes and paired native captures.
- Extend the co-op NPC ability sweep from 257 ordinary variants to 323 including authored captain profiles, and verify 48 secondary actions with matching two-client receive content.
- Extend the co-op NPC sweep from 323 to 335 variants with Zelem Haster ally buffs and Rezzer resurrection, and verify 54 secondary actions across 389 matching two-client cast windows.
- Admit all three Shadow Boss minion ranks to the controlled co-op sweep and verify Shadow Boss Minion Bolt damage with exact two-client packet parity.
- Complete controlled NPC follow-on projectiles, paired beam links, clones, and pack actions through their authored effects and owned cleanup.
- Move Stealth Attack enemies to caster-reachable destinations so their stealth, fear, and hits play through in co-op.
- Align Shadow Boss and Cryos Boss melee selection with pursuit stop distance, preventing repeated pursuit at the melee boundary.
- Expose authored boss triggers to scenarios and verify six first-campaign boss encounters with paired native action captures.
- Retire Phantom Charge and Omni Shield action leases when their release packets commit, preventing late rejected responses.
- [#140](https://github.com/darkspinnet/darkspin/issues/140) Show live remote server availability and versions, block unreachable launches, and enforce matching client/server major and minor versions before launch and at login while allowing patch and unstable differences.
- [#140](https://github.com/darkspinnet/darkspin/issues/140) Add a Docker maintenance update command that reuses player warnings, clean shutdown, backups, and bootstrap recovery, including when automatic updates are disabled.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Accept build-103 signed editor costs so hero resets and removed cosmetic edits can refund DNA instead of returning an error.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Reset the vendor page when leaving the Parts filter, preventing stale page indices from addressing the smaller Buyback list after inventory closes.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Publish Reconstruct's animation reset and terminal release when action recovery interrupts its healing channel.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Synchronize native hero health and maximum health alongside the squad HUD when Reconstruct's temporary health-capacity buff changes or expires.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Restore selected campaign security portals' inactive sphere and authored one-second power-up and power-down effect transitions.
- [#141](https://github.com/darkspinnet/darkspin/issues/141) Use Fast Swipe's authored 2.5-unit hit allowance beyond actor footprints instead of rejecting every hit outside direct contact.

### 2026-10-27

- [#139](https://github.com/darkspinnet/darkspin/issues/139) Preserve the configured advertised gameplay address instead of replacing it with a private TCP listener address during remote game setup.
- [#138](https://github.com/darkspinnet/darkspin/issues/138) Preserve accepted Plasma Column and Arboreal Might lifetimes when unrelated commands are rejected or expire, including their reserved visual-effect slots.
- [#138](https://github.com/darkspinnet/darkspin/issues/138) Keep Hardened Mantle's effect slot reserved through action recovery so its later expiry cannot remove a newly cast ability's visual effect.
- Make Corruptor portal placement reproducible with a run-owned saved RNG stream and ordered portal waves instead of clock seeds and competing timers.
- Restore missing Cryos stalagmites and blockers, Infinity factory lights and plasma pools, and selected Obelisk scenery with authored placement flags.
- Seed replay populations from the durable run seed, map and difficulty instead of transient game IDs.
- Apply configured scenario seeds before replay destination selection and release stopped audit profiles from authenticated server slots.
- Support up to eight rolling parallel Lua client sessions on one server, expose each launched client's PID and instance ID, and wait for external observer capture signals.
- Restore the 15 server-owned Nocturna 2 Wanderer plant placements and their native collision objects.
- Restore selected Nocturna and Verdanth rock and flower colliders, and match build-103 navigation bounds and headings for tilted scenery.
- Replicate authored Nocturna collision boxes to the client and project nearby edge positions onto free terrain, keeping client movement aligned with the selected server blockers.
- Expand Nocturna wall diagnostics from one report seed to paired WandererA/B layouts with all other selected variations held fixed.
- Move gameplay profile saves from blocking SQL writes to coalesced memory snapshots, with background writes at safe Continue checkpoints, idle periods, and a five-minute fallback.
- [#137](https://github.com/darkspinnet/darkspin/issues/137) Persist combat statistics through a focused SQLite stat-row update instead of rewriting every creature, item and other profile record on each hit.
- [#137](https://github.com/darkspinnet/darkspin/issues/137) Separate new loot from existing item and catalyst pickups using projected ring placements when space is available, preventing obelisk drops from covering each other.
- [#137](https://github.com/darkspinnet/darkspin/issues/137) Put Laser Units and Blastopods into combat state before pursuit and firing so their zero-speed dormant state does not persist between attacks.
- [#136](https://github.com/darkspinnet/darkspin/issues/136) Restore Thunderstorm's channel bar by publishing its projected channel duration instead of an empty start-to-commit interval.
- [#136](https://github.com/darkspinnet/darkspin/issues/136) Resume surviving enemies after Terrifying Curse's projectile and splash fear expire, preserving any overlapping fear that is still active.

### 2026-10-26


- [#134](https://github.com/darkspinnet/darkspin/issues/134) Use primary melee reach for Pouncing Stalker's selected target instead of the smaller additional-target arc, preventing captains from repeatedly swiping without reaching the hero.
- [#134](https://github.com/darkspinnet/darkspin/issues/134) Restore temporary charge movement state when Terrifying Curse interrupts an enemy, and retire interrupted charge follow-ups and Wraith Drifter continuations with their original action generation.
- [#133](https://github.com/darkspinnet/darkspin/issues/133) Preserve equipped movement and attack-speed bonuses when temporary slows apply or expire, and include equipment movement bonuses at mission entry.
- [#133](https://github.com/darkspinnet/darkspin/issues/133) Restore Celestial Comet's build-103 knockback distance, speed and recovery through the existing navigation-clipped forced-movement path.
- [#133](https://github.com/darkspinnet/darkspin/issues/133) Enable Necrotic Leech and its ranked variants to use their authored combat strafing between attacks.
- [#131](https://github.com/darkspinnet/darkspin/issues/131) Correct hero profiles from duplicated core-stat totals to build 103's base-plus-bonus format without increasing combat health.
- [#131](https://github.com/darkspinnet/darkspin/issues/131) Show equipped secondary stats in hero profiles using native whole-percent units and the complete supported stat-token set.
- [#131](https://github.com/darkspinnet/darkspin/issues/131) Prevent consecutive replay maps when another unlocked destination is available, preserving retained offers and first-run progression.
- [#131](https://github.com/darkspinnet/darkspin/issues/131) Prefer unused enemies in replay roster draws, retaining repeated slots only when the source pool lacks alternatives.
- [#130](https://github.com/darkspinnet/darkspin/issues/130) Gate optional Mutation Agent opening waves and barriers on completed campaign progression, preserving scripted initial-mission and boss-arena encounters.
- [#130](https://github.com/darkspinnet/darkspin/issues/130) Reply to queued basic-attack predictions replaced by an accepted ability instead of silently discarding their response token.
- [#129](https://github.com/darkspinnet/darkspin/issues/129) Defer portal contact polling during hero deployment so a portal cannot relocate the incoming hero before a delayed switch arrival places it back at the old position.
- [#129](https://github.com/darkspinnet/darkspin/issues/129) Restore the authored immobilization during enemy sleep effects and avoid repeated position corrections for held movement at the sleeping hero's stopped pose.
- [#129](https://github.com/darkspinnet/darkspin/issues/129) Stop held movement polls from replaying position corrections during tunnel traversal; the authored approach and exit walks remain unresolved.
- [#129](https://github.com/darkspinnet/darkspin/issues/129) Align Stinger circling movement with the server's lateral destination and preserve facing toward the hero using the build-103 movement contract.
- [#129](https://github.com/darkspinnet/darkspin/issues/129) Place Gravitic Regulator and Stabilizer DNA beyond their retained collision footprint, with terrain projection and a safe fallback at the hero when navigation is unavailable.
- Save completed unranked PvP match results and lifetime win/loss, kill/death, fight-time, damage and healing statistics for both players, with atomic profile updates, duplicate protection and save retries.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Restore Enrage and Tree of Life healing in PvP through their normal runtimes, with actual healing totals and round cleanup.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Restore Arboreal Might squad support and shared Celestial Comet, Time Lapse, melee-combo and projectile delivery paths in PvP instead of reducing these executions to immediate single-target hits.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Reply to canceled or replaced pending basic-attack requests so releasing held attacks does not leave the client unable to cast another ability.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Restore best-of-three PvP rounds with native victory/defeat overlays, a five-second pause, squad reselection and a fresh prep-area countdown between fights.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Replace fabricated PvP round scores, one-second duration and zero damage totals with recorded rounds, fight time and effective damage, retaining both players in completed results.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Restore build 103's native PvP prep-area countdown by sending its timer before GameStart and aligning combat entry with the authored animation.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Add a native no-party 1v1 scenario that independently queues both players and verifies shared Arena admission and combat readiness.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Exclude the dying hero from automatic reserve selection so a squad can continue fighting instead of becoming stuck with a dead deployed hero.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Preserve remaining Arena participants when the host opens results instead of aborting the opponent's pending results screen.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Add native PvP combat and knockout investigation scenarios with read-only squad, swap-cooldown and outcome snapshots for packet review.

### 2026-10-25

- [#128](https://github.com/darkspinnet/darkspin/issues/128) Drive the 1v1 scenario through native PvP / Unranked / 1v1 selection and Start, with verified party readiness and arena-owned world observations.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Fix PvP loading by sorting game attributes for build 103's binary-search lookup, accepting the native two-player Unranked 1v1 party, and honoring owned unlocked squads offered by the Arena selector.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Accept PvP scenario party invitations through native UI input instead of the server join fixture, wait for shared membership, and capture Navigation state and diagnostics when Arena acceptance stalls.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Start PvP scenarios from Navigation with established parties, using one shared two-player party for 1v1 and paired team parties for 2v2 instead of silently creating singleton parties from Arsenal.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Use pinned Blaze session IDs instead of account IDs for PvP scenario roster and host-session fields, matching production PvP setup.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Make campaign enemy targets adjustable from the fixed 15 per route section to 10–60 in Server Rules, preserving 15 by default and including the mission's effective target in bug reports and shared settings.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Prepare PvP scenarios with real owned playgroups and native user-group join notifications instead of unsolicited create/join callbacks, and identify which ownership field changes when a scenario loses its match.
- [#128](https://github.com/darkspinnet/darkspin/issues/128) Include Arena roster, squad-selection and loading handshake state in sync snapshots, and retain squad-accept rejection reasons beyond the ordinary log tail.
- Expand bug reports with rolling build-103 attack, movement-intent and camera/hero state, mouse/focus events, and explicit sampling gaps to investigate transient client/server desync.
- [#127](https://github.com/darkspinnet/darkspin/issues/127) Restore AcFreeze's build-103 Frozen attribute, attached ice block and ice-breaking effect, with cleanup on expiry, cleanse, death and hero changes.
- [#126](https://github.com/darkspinnet/darkspin/issues/126) Persist DNA pickups outside the global gameplay lock so account saves cannot block movement, attacks and NPC callbacks, while preserving pickup reservations and co-op grants.
- [#126](https://github.com/darkspinnet/darkspin/issues/126) Route targeted pursuit toward a walkable contact within attack range when an enemy's center lies inside a collision blocker instead of repeatedly rejecting the pursuit goal.
- Improve bug-report evidence by allowing five seconds for atomic client snapshot publication and attaching rate-limited, trace-labeled stack profiles for server dispatch stalls over 250 ms.
- [#125](https://github.com/darkspinnet/darkspin/issues/125) Replicate the client-authored deployment movement hold during hero arrival and switching, and avoid repeated position corrections for held movement at the locked pose.
- [#125](https://github.com/darkspinnet/darkspin/issues/125) Sample Ride the Lightning's admission time after acquiring the simulation lock to prevent stale timestamps from rejecting the cast with movement time regressed.
- Reduce navigation-footprint startup reads from the full asset catalog to noun names and extend the shared simulation-content load deadline from 10 to 60 seconds.
- [#124](https://github.com/darkspinnet/darkspin/issues/124) Fix black story movies after Beam Out by selecting the authored gameplay-return camera and fade-in before playback, and remove the client movie-material override.
- [#124](https://github.com/darkspinnet/darkspin/issues/124) Add a mission 1-2 completion cinematic scenario with native playback observations, screenshots and blank-screen diagnostics before ship voting.
- [#124](https://github.com/darkspinnet/darkspin/issues/124) Match the cinematic scenario's completion check to developer victory and expose screenshot pixel metrics to Lua so sustained black movie frames are detected.
- [#123](https://github.com/darkspinnet/darkspin/issues/123) Change replay missions from fixed destinations to shared maps unlocked by every player, with eligible randomized creature rosters, cross-pool duplicates, map-and-difficulty captains, and retained previews and resumes.
- [#123](https://github.com/darkspinnet/darkspin/issues/123) Preserve campaign enemy preview slots in selected roster order, including repeated nouns, instead of sorting and deduplicating their portraits.
- [#122](https://github.com/darkspinnet/darkspin/issues/122) Queue early ground-targeted and held basic attacks with their latest native response token instead of leaving them blocked behind unanswered input or older server-generated repeats.
- [#122](https://github.com/darkspinnet/darkspin/issues/122) Keep stationary basic attack animation offsets from accumulating into permanent hero movement.
- [#122](https://github.com/darkspinnet/darkspin/issues/122) Keep Sage unavailable until his authored tutorial introduction and preserve owned starter appearances and resources when he unlocks.
- [#122](https://github.com/darkspinnet/darkspin/issues/122) Stop Invincitron pursuit while its shield is active and resume pursuit when the shield ends.
- [#122](https://github.com/darkspinnet/darkspin/issues/122) Preserve authored portal rotations in mission 1-1 on initial spawn, checkpoint restoration and rejoin instead of resetting them to zero.
- [#120](https://github.com/darkspinnet/darkspin/issues/120) Defer early targeted basic attack repeats until the current attack releases instead of dropping their response and leaving the client blocked on its prediction timeout.
- [#118](https://github.com/darkspinnet/darkspin/issues/118) Use completed campaign progression for Mutation Agent eligibility, restoring agents and follow-up horde waves in earlier missions after the configured unlock (2-3 by default).
- [#118](https://github.com/darkspinnet/darkspin/issues/118) Retract horde fences through the client's door-open state instead of deleting them immediately, and restore completed fences open and nonblocking on rejoin.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Restore painted Body display when entering from Equip in both creature editors by completing native skin and material initialization.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Restore Tork's Sprout projectile lob movement and turn Tork and Char toward their basic attack targets.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Hold Tork's native movement during Sleeping Cloud and release it on cleanup instead of repeatedly snapping him back when walking is attempted.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Keep Auto Turret and Attractor Bomb at their placement positions instead of moving them with their owner.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Preserve Savage's ally and Healing Sprite through unrelated rejected commands and send their removal packets during failure cleanup instead of leaving client ghosts.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Restore Lifeforce Siphon for Skar and Wraith and preserve Shadow Cloak's guaranteed critical on its triggering melee attack.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Preserve active Proximity Mine, Dimensional Rift, Virulent Vines and Arboreal Might through unrelated rejected-command recovery.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Replicate ordinary enemy pursuit slows from Strangling Briars and Time Bubble to client locomotion and restore movement when they expire.
- [#119](https://github.com/darkspinnet/darkspin/issues/119) Restore Pain Hounds' client-authored cooldown and power cost.
- [#117](https://github.com/darkspinnet/darkspin/issues/117) Restore Missile Barrage's client-authored nonvertical descent slope while preserving impact points instead of sending exactly vertical missile trajectories.
- [#116](https://github.com/darkspinnet/darkspin/issues/116) Preserve accepted basic attacks when repeat input or held-aim updates arrive instead of falsely rejecting them and canceling their hits and release callbacks.
- [#115](https://github.com/darkspinnet/darkspin/issues/115) Allow fully mitigated hits to complete without damage text or failed melee actions, preventing repeated recovery baselines from replaying hero warp-in effects.

### 2026-10-24

- [#114](https://github.com/darkspinnet/darkspin/issues/114) Close active horde barriers with the client-authored door state and enable collision instead of retaining their initially open, non-colliding placement.
- [#112](https://github.com/darkspinnet/darkspin/issues/112) Preserve Pain Hounds' client-authored 1.9-second death animation when their duration expires or their owner deactivates them instead of deleting them immediately.
- [#112](https://github.com/darkspinnet/darkspin/issues/112) Replicate the client-authored Immobilized attribute during enemy stuns and avoid redundant movement corrections while the stunned hero remains in place.
- [#111](https://github.com/darkspinnet/darkspin/issues/111) Use the Corruptor's authored stage-two reward class at final defeat instead of retaining stage one's zero-challenge, no-equipment drop settings.
- [#111](https://github.com/darkspinnet/darkspin/issues/111) Play the Corruptor's distinct first-stage blink-out death animation while preserving its final-stage death animation and correct rejoin presentation.
- [#111](https://github.com/darkspinnet/darkspin/issues/111) Restore the Corruptor's authored transition with an 11.2-second death animation, a portal-clear wait capped at 120 seconds, and a two-second exit delay before stage two.
- [#111](https://github.com/darkspinnet/darkspin/issues/111) Preserve the Corruptor's existing minions through its first-stage transition and retire only remaining transition portals before stage two.
- [#111](https://github.com/darkspinnet/darkspin/issues/111) Replicate the Corruptor's Shadow Charge speed increase to the native mover and restore it on arrival, interruption, or phase replacement to prevent position snapping.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Track obelisk approach movement on the server and complete the interaction on arrival instead of repeatedly returning pursuit responses from a stale hero position.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Delay the Corruptor's phase controller until its client-authored entrance and completion publication finish, preventing pursuit during the cutscene.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Replicate the client-authored Immobilized attribute for enemy roots and avoid redundant correction teleports while the hero remains in place.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Keep one committed campaign clock stream per session so duplicate backward updates cannot corrupt native cooldown timing, including Supernova.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Preserve earned cash-out rewards when inventory is full, allowing the bounded reward batch above capacity instead of leaving placeholder reward cards.
- [#110](https://github.com/darkspinnet/darkspin/issues/110) Preserve the running basic attack when repeated input arrives during its accepted cycle instead of sending rejections that reset its native animation.
- [#106](https://github.com/darkspinnet/darkspin/issues/106) Correct Grappling Pulsar's pull effects from duplicate persistent world orbs to client-authored victim and linked beam attachments, removing both when the pull ends or its actors are retired.
- [#106](https://github.com/darkspinnet/darkspin/issues/106) Restore the Corruptor's first-stage death animation before its second-stage introduction, and preserve the transport identity needed to resume its second-stage attacks.
- [#106](https://github.com/darkspinnet/darkspin/issues/106) Preserve Lightning Juggernaut movement during charge redirects instead of repeatedly resetting its native mover and snapping at arrival.
- [#106](https://github.com/darkspinnet/darkspin/issues/106) Reconcile a controlled hero's position after an accepted stop when navigation leaves a significant horizontal client/server mismatch.
- [#108](https://github.com/darkspinnet/darkspin/issues/108) Fix the launcher getting stuck on Update available after preparation finishes, allowing automatic updates and the Patch button to start the update instead of treating it as ongoing preparation.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Move editor save errors from the Accept hover tooltip to the native on-screen hint area, retaining error numbers and explanations with scrollable and automatic paging.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Apply imported creature fitting to separately rendered parts as well as the body, preserving eye attachment positions and proportions across native poses.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Evaluate Mod emote movement eligibility at the current time instead of rejecting a completed path from its stale movement snapshot, and include eligibility details in rejection logs.

### 2026-10-23

- [#104](https://github.com/darkspinnet/darkspin/issues/104) Name save error 28 as a core-body template mismatch, explain why leg removal can trigger it, and reuse the native Accept tooltip with wrapped text instead of attaching competing save details.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Forward `/emote` through the client chat command handler so Mod emote requests reach the existing server handler instead of being rejected as an invalid command.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Revert the parts palette bounds change that separated the frame from its cards and enlarged the grid outside the panel.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Restore native mode 0 for Equip and track Body selection separately, keeping weapon placement and the equipment catalogue independent of the private body-parts palette.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Rework Mod Body category headers into aligned native radio-button frames with square icons and centered paging arrows, removing the legacy selected-tab flourish and animated strip decoration.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Give the Mod Body tab native radio-button selection and replace its ineffective hover effects toggle with the painted model render groups, preserving native picking and manipulation state.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Distinguish the Mod Body tab from Equipment using an installed limb icon over a native button frame instead of duplicating Equipment artwork.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Start Test Creature playback automatically, give walking a native movement route, cycle manual emotes through multiple dances and battle roar, and route preview voice cues through the current mouth family.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Adapt the full Import Editor environment's terrain and central platform materials through private runtime model aliases, extending ground compatibility beyond the fallback backdrop.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Move Mod editor save diagnostics from the custom Flash panel to the native Accept tooltip, with mouse-wheel paging for additional errors.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Enlarge Mod Body part previews from a ten-row grid to four columns and five rows, paging remaining parts in batches of twenty.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Change Mod Body category tabs from the classic cyan strip to installed Darkspore equipment tab skins while retaining category symbols, tooltips, selection, and paging.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Preload the Mod Body catalogue during editor entry and change card creation from eager all-page construction to selected-page-first batches with gradual off-screen warming.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Rename the separate Arsenal scene action to Import Editor and restore its availability by adapting the correct render-model resource, with the original scene retained if floor adaptation is unsupported.
- [#105](https://github.com/darkspinnet/darkspin/issues/105) Replicate the client-authored CaptainModifier on captain spawn and rejoin using a dedicated permanent handle, preserving existing calculated stats and scale.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Replace embedded palette assets with direct loading of installed native layouts and Fang adjustments to the loaded window instances.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Add Test Creature and Return to Body controls to the imported Mod editor, retain native skin baking, and enable its idle-animation update and message handling within scoped native calls.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Adapt the imported backdrop's lit paving and ground materials to its textured unlit renderer.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Suppress the native lobby level's static-model rendering and optional pedestal models in the imported creature-editor scene while retaining its creature, backdrop, and editor controls.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Restore native Equip and Detail tab visibility in the imported creature-editor scene and restore the Detail palette root when leaving Mod Body mode.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Use installed native UI resources for the parts palette, with larger four-column previews and native paging with up to forty parts per page.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Add Body category tooltips with recovered native labels and readable fallback titles for parts whose authored names remain internal placeholders.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Restore the native creature-parts palette in Mod Body mode with compatible creature cards and native part dragging, attachment, and symmetry.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Route core foot placement in Mod Body mode from the stock hero attachment controller to the general creature manipulator, retaining native symmetry and edit history.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Keep the imported editor environment across owned-hero switches and isolate its Body view from native room geometry and combat stats while retaining equipment, detail, paint, preview, and save controls.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Keep the Mod Arsenal Creature Editor button enabled for the last eligible creature after its hover menu closes, while rechecking ownership and creature identity before opening it.
- [#104](https://github.com/darkspinnet/darkspin/issues/104) Add a Mod Arsenal Creature Editor button that selects the original creature-editor backdrop and lighting through private on-demand resource aliases while retaining the selected hero's body controls and save flow.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Expand Mod Creature Edit save diagnostics from a single native message to a paged panel covering all 128 validation bits, with shared creature-editor error names and trace details for unmapped failures.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Give native part hover and selection highlights a cool blue color in the Mod Body tab to distinguish them from cyan bones and white joints.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Increase Mod Body overlay contrast from muted pink to bright cyan, with white highlighted vertebrae and stronger hover opacity while preserving native fading.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Expand Mod Creature Edit from bound imports to all owned heroes, including stock hero appearance-save compatibility without requiring import bindings.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Allow native body and bone picking in the Mod Body tab by clearing the player editor's exclusion filters while that tab is active.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Give the Mod Body tab fixed drawing bounds and a centered wrench so its background and click area align with the native editor tabs.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Separate the Mod Body tab from equipment mode and synchronize native tab selection when switching between editor controls.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Correct creation-cache index-size parsing so Mod scans do not treat the following header word as part of the size, and identify the failing package in scan errors.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Match the Launch Modded button to the Mod tab's amber accent instead of the default green.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Rename the Mod Arsenal action to Creature Edit and match its spacing to the native menu rows.
- [#103](https://github.com/darkspinnet/darkspin/issues/103) Add a Mod-only Creature Editor action to bound heroes' Arsenal menus, enabling retained body and limb controls through the selected hero's existing editor and save flow.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Restore authored fixed catalyst bonuses instead of scaling percentage effects by item level, including Attack Speed from 73% to 5% for a common level-73 catalyst.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Include equipped-part secondary attributes in hero profile More Stats without double counting saved editor values.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Cancel accepted pursuits and held basic attacks when sleep or another movement-stopping control effect takes hold.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Restore Charged Strike's pursuing melee definition instead of classifying its target taunt as the entire ability.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Retire Voltroid charge beams when either endpoint dies, including retained multiplayer owners.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Track Kinetic Wave's push effect and remove it on landing cleanup, target death and session shutdown.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Preserve Ecostabilizer damaged models after destruction and reconnect, and restore Dysfunctional Ecostabilizer's authored warning and periodic freezing wave.
- [#102](https://github.com/darkspinnet/darkspin/issues/102) Preserve authored security teleporter rotations and remove duplicate retirement packets during initial presentation.

### 2026-10-22

- Apply bound Mod creature sizing to final model transforms instead of animation rig inputs so cached and animated models use the same visual enlargement.
- Reduce the automatic enlargement cap for creatures bound to Mod heroes from 2x to 1.5x native visual size, preserving proportions without saving per-binding multipliers.
- Expand Mod bindings from heroes to categorized character nouns, with automatic fitting from shared noun size data and imported rest bounds instead of saved per-binding scale multipliers.
- Add `/emote` happy, laugh, scared, swoon, roar, backflip, flex and yawn for bound creatures in Mod missions, with native animation playback and multiplayer presentation.
- Route Mod creature-editor music from Spore's general sound groups through native music groups using a private in-memory event, retaining native playback handles and exit cleanup.
- Extend bound Mod creatures' voices to combat, reactions, idles and taunts using mouth-matched sound families and native animation cue timing.
- Use bound creature portraits in Mod squad and HUD image controls and template profiles while retaining Darkhero names.
- Keep Mod Crogenitor details visible across tab switches and disable dependent actions while refreshing validation in the background.
- Match the top-left Dark Spin logo to each tab's accent, including blue for Remote and purple for Detached alongside Mod's amber.
- Add per-hero Mod size targets with uniform fitting to assembled rest bounds, preserving imported proportions and native presentation scales.
- Play mouth-matched vocalizations with bound Mod creatures' dance animations and stop their audio on movement, animation interruption or model replacement.
- Expand editor part-scale limits for explicitly bound Mod creatures so imported proportions remain unchanged, while retaining missing-part, finite-scale and other native validation checks.
- Load audio banks for imported Mod creatures so native mouth and footstep selection can resolve their sounds.
- Initialize missing material settings on bound Mod creatures with Blitz's native material settings while preserving paint and existing materials.
- Keep edited creatures bound to their Mod heroes after native editor saves, and retain their saved appearances across Mod relaunches instead of restoring the original import.
- Widen the Mod Crogenitor binding editor, compact creature and hero selectors into one row, trim introductory copy, and replace binding editing with delete-and-recreate.
- Use explicitly bound creatures as their Mod appearance baselines, preserving native validation checks while allowing their bodies to differ from the stock hero template.
- Remove Mod status messages beneath the Crogenitor selector to match the standard profile layout.
- Stop Mod settings from automatically selecting and highlighting the path when opened.
- Identify modded launcher and in-game bug reports with Mod filename prefixes, explicit session metadata, versioned mod component names, and the isolated Mod server logs.
- [#101](https://github.com/darkspinnet/darkspin/issues/101) Restore Shockwave's authored melee strike, hit radius and impact effect so casts can apply damage and start their cooldown.
- [#101](https://github.com/darkspinnet/darkspin/issues/101) Correct Arc Weld's cast range to include both actors' footprints, restore its authored chain radius and allow hostile targets attacking other heroes.
- [#101](https://github.com/darkspinnet/darkspin/issues/101) Remove Mutation Agent's duplicate model effect at object creation, leaving activation and rejoin to publish its authored persistent effects.
- Replace converted package snapshots with Mod-only Fang streams that translate DBBF indexes in memory and read original resource payloads on demand.
- Give Mod a distinct amber primary color across its launcher view, creation wizard, settings, and dropdowns.
- Change converted package indexes from per-entry instance-high words to the shared zero word required, rebuilding cached mounts and retrying imported appearances.
- Convert DBBF caches to launcher-owned DBPF snapshots for Mod launches and refresh creature appearance revisions so rejected imports are requested again.
- Change Mod from a persistent binding panel to the standard Crogenitor view, with bindings managed through Edit Crogenitor and the creation wizard.
- Add experimental Mod Crogenitors with discovery, creature and hero portraits, editable profile bindings, native resource loading attempts, and isolated mod.db launches.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Expose all Mutation Agent horde settings in the launcher's Server Rules dialog, including validation, saving, reloading and GitHub feedback export.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Keep horde followups alive through player disconnects, preserve their delay, and deliver Mutation Agent spawns before their effects and movement.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Add server configuration for Mutation Agent horde eligibility, wave count, spawn wave, delay and encounter completion, applied to new missions.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Recover stale Mutation Agent life presentation through targeted baseline recreation and prevent acknowledged feedback from replaying structural packets in queued replacements.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Restore combat music input from current per-hero enemy targeting counts, clearing stale counts and refreshing through busy combat, hero switching and reconnects.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Replace Mutation Agents' instant nearby promotion with authored ally selection, movement, timed beams and target-owned elite transformations.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Restore Mutation Agent aura timing, hero and companion targeting, transformation immunities and immediate death deletion, with reliable damage retries and co-op feedback.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Preserve Mutation Agent progress and accepted callbacks through resurrection, rejoin and safe checkpoint recovery; checkpoint format advances from 10 to 11 and older checkpoints cannot resume.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Correct Krel's passive stun activation tracking and preserve Poison Nova's prior source snapshot when a refresh fails.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Keep Overdrive meters and combat attributes current through expiry, co-op ownership changes and reconnects.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Restore authored chance, animation and timing for supported NPC first-aggro reactions without rerolling on retries.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Add survival, health-obelisk avoidance and Quest Crystal objectives, including shared quest pickups, pursuit and reliable reconnect presentation.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Preserve objective event subscriptions, player counters and pending quest drops through checkpoint recovery; checkpoint format advances from 9 to 10 and older checkpoints cannot resume.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Correct boss entrance timing, camera focus and facing, delay SpawnEater's entrance animation as authored, and restore elapsed entrance poses on rejoin without replaying expired camera requests.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Preserve introduction progress through safe checkpoint restart; checkpoint format advances from 8 to 9 and older checkpoints cannot resume.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Restore Scaldron's second entrance protection and nearby NPC and companion holds, preserving the original deadline, ordered co-op presentation and phase recovery through disconnects and preparation failures.
- [#100](https://github.com/darkspinnet/darkspin/issues/100) Restore Citadel charging-target animation resets and cinematic interruption rules while preserving transfers whose initial hit was already accepted.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve channel effect creation and removal order through co-op reconnects, hold visual slots until removal delivery, and prevent stale drain callbacks from changing replacement actions.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve initial environmental explosion feedback and corpse deadlines through co-op ownership changes, and settle accepted blasts before world reset or shutdown without repeating damage or rewards.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct Savage Rage's fractional and critical healing, preserve its accepted initial healing feedback, and use continuous healing ranges for Strangling Briars and Sporogenesis.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct Time Lapse's damage-history cutoff and prevent late Plasma Column or healing-channel failures from restoring stale mana and cooldown state.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve accepted healing feedback when statistics recording fails, and exclude destructible fixtures from NPC damage objectives.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Plasma Wreath's damage-triggered retaliation, creature targeting and ranked effects, preserve accepted casts through recovery, and hold visual slots until removal is delivered.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve supported objective counters through checkpoint rejoin and apply campaign difficulty and stage scaling; checkpoint format advances from 7 to 8 and older checkpoints cannot resume.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct Voodoo Charm's dead-contact admission and healing feedback, preserve Savage Ally resurrection ownership through co-op reconnects, and capture Savage Rage healing attributes at activation.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Resume ordinary NPC entrances after co-op ownership changes, preserve Quantum Blink's random facing, and correct local movement rejected by sleep or stun.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Apply tutorial and world unlock callbacks to eligible party members and restore the robot entrance's authored timing and animation.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Fire Elemental and Plasma Sentinel pet death animations and Drainer's delayed overload explosion with ordered damage, corpse cleanup and rejoin handling.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Strangling Briars' ranked allied healing, hostile roots and movement slow, including independent root expiry, cleansing and rejoin presentation.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Apply operative cage ranks, Cyber pulse timing and health or accumulated-damage escape rules while preserving committed co-op presentation.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve Toxic Spores' original poison source and independent cloud-tail lifetime, and correct Expunge's remaining-damage budgets and modifier cleanup.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve environmental disease and burn source snapshots and tick positions when an active co-op peer takes over, including disconnects before scheduling or publication.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Sporogenesis' independent healing callbacks and retain pending heals through reconnect handover without extending their lifetime.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Give Omni Shield independent overlapping children with authored activation and expiry, hit-time payment and cleanse, retained protection and safe release responses.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct Dimensional Rift's banished-target admission and ranked cooldown, Time Lapse's current Dexterity input, and Plasma Column's tick count, timing and current source attributes.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Poison Nova's upgraded refresh cue, Psistorm's fractional tick count and Sleeping Cloud's per-cloud sleep-attempt history.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Clear Rooting Plague roots on their own deadlines, cleansing and target death, and publish infection cleanup through switching, disconnects and co-op teardown.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Voodoo Charm's authored mana-return effect on qualifying kills even when resources are full.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct Nightmare Vine root damage from fixed Spectral/Physical damage to the authored Elements/Energy range, radius and impact effect.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Plasma Wreath's ranked orb counts, damage, defense bonus and upgraded haste lifetime, with co-op expiry and departure cleanup.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Allow Rooting Plague recasts to replace primary disease and roots while preserving existing spread infections and their original damage credit, and keep spread ticking on authored deadlines while infections remain.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Extend Voodoo Charm to eligible allied combat companions, restoring their own Overdrive health return on kills and preserving death and co-op ownership rules.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve equipment affix modifier grants and ability improvements in the content database and catalog for inspection.
- [#98](https://github.com/darkspinnet/darkspin/issues/98) Restore Corruptor's final-stage boss loot eligibility after its stage-two noun transition.
- [#98](https://github.com/darkspinnet/darkspin/issues/98) Keep Invincitron's drone orbit following its living owner between combat actions instead of stopping when attack state clears.
- [#98](https://github.com/darkspinnet/darkspin/issues/98) Ignore deaths of summons outside the admitted horde wave so auxiliary drones cannot reject combat updates or alter wave completion.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Calculate NPC DNA drops from their class and active Elite challenge with the authored amount tuning instead of a fixed source amount.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Apply the recipient's co-op item-level floor to pickup and Cash Out rewards while preserving selected item identities and retry behavior.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Reject resolved affix combinations with no positive combined modifier during generation and stat calculation, including weapon fallback handling.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve boss introduction deadlines through co-op ownership changes and restore the remaining cinematic hold on rejoin without restarting the entrance for other players.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Remove Rooting Plague's shorter upgraded root at its own expiry and clean up roots retained by Expunge when their target dies.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Apply the authored Elite reward challenge bonus to equipment and catalyst drops using the NPC's actual modifier affix.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve authored audio triggers and their nested geometry in the content database for inspection, including separate noun definitions and marker overrides.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Add a read-only Lua audit command that reports bytecode integrity, dependency links, callback metadata and production hero definitions while keeping unverified gameplay behavior explicit.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore missing basic-attack burn, vulnerability, haste, weakness, silence and knockback callbacks with their authored stacking and expiry rules.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Savage pet vulnerability and owner resurrection, including revival indicators, failed-revival cleanup and protection against premature squad defeat.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Correct passive rank and Overdrive bonuses, nonbasic-ability stun charging, companion counts and supported passive reactivation when entering Overdrive.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Arc Weld chain hits, Rewind's allied hero cooldown reduction and Expunge's consumption of supported co-op damage-over-time effects.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Quantum Blink position and animation on interruption, clear retained immunity and keep co-op hero positions consistent through cleanup and rejoin.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Initialize Titan's passive shield immediately on activation while preserving its delayed recharge after breaking.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Flame Surge's piercing wave, authored collision volume, growing hit filter and contact effects.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Sage's shared companion refill timing, distance recall, emergence and burrow, with consistent ownership and presentation through switching, Overdrive and co-op rejoin.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Regenerate Titan's depleted shield on its authored timer and retain its recharge deadline and presentation through reconnects.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Publish scheduled Overdrive updates to co-op peers after transport commit and start companion polling after the owner's presentation is sent.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Resolve 480 previously unlinked Lua dependencies using native resource identities while retaining explicit diagnostics for unresolved references.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Allow Krel's charged stun to trigger from qualifying child damage and start its retention window on the first qualifying hit.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve Voodoo Charm's first accepted aura owner through overlapping providers, death, Overdrive entry and co-op disconnect/rejoin.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Extend Rewind to eligible allied combat companions while preserving accepted attack release timing and co-op ownership.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Let Expunge consume Rooting Plague's remaining disease damage while preserving its separate root, and credit co-op damage transitions to the original damage-over-time owner.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Preserve authored NPC introduction delays on scheduling failure and prevent stale boss activation or cleanup from affecting replacement actions.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Make Pummel's silence respect Unstoppable immunity while preserving its separate repeat-hit marker.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Restore Quantum Blink's initial hit plus five strikes, correct overlapping-target placement, and release immediately when no targets remain without the unused ending pause.
- [#99](https://github.com/darkspinnet/darkspin/issues/99) Give Rooting Plague immunity its authored seven-second lifetime across co-op owners and let Expunge consume Plasma Sentinel's remaining burn damage.

### 2026-10-21

- Restore Shielded affix absorption and visuals across NPC spawns, regenerate shields on their client-authored timer, and preserve them through DLS-1227's half-health invincibility transition.
- Restore CaptainModifier crowd-control resistance and multiplayer timing bonuses, plus Frenzied attack-speed and cooldown bonuses.
- Restore Tough's type-dependent HP bonus, Accurate critical rating, Ghostly and Reflective defense ratings, and Armored and Sloth Passive flat armor.
- Restore Spiky melee retaliation and one-time Persistent resurrection with native effects and protection against duplicate loot and premature encounter completion.
- Restore non-stacking enemy aura propagation and cleanup, including Frenzied, Ghostly, Reflective, Spiky, Shifted, Surefooted, Unstoppable and Persistent recipients.
- Restore Packfly Passive's ranked nearby-helper bonuses and effect tiers, replacing the fixed one-ally bonus with up to seven helpers within eight units.
- Restore the client-authored CaptainModifier and Deadly affix damage bonuses in the shared enemy damage calculation.
- Preserve authored captain names and affixes for /spawn, matching normal encounter spawning.
- Restore the client-backed CaptainModifier HP bonus across captain encounters, population spawns and /spawn, increasing first-run solo Illust from 105 to 300 HP without compounding on continue/rejoin.
- Replace the captain 1.4 spawn-scale override with the client-authored CaptainModifier BodyScale bonus, preserving it through continue/rejoin and combat growth effects.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Correct rooted heroes through native owner-aware locomotion and pose updates so local movement prediction cannot bypass the server's stop.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Stop Acid Shell's existing pursuit when it retracts into its shell and resume attacks after recovery.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Retire authored security teleport pads across campaign levels before creating server presentation anchors, preventing doubled pads.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Calculate Voltroid discharge damage from its current charge count instead of maximum charge, and keep its lasting charge glow from drawing a continuous ally beam.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Keep Citadel boss factory vents in their dead graphics state after damage and resume their authored fire trap instead of exploding and removing them.
- [#96](https://github.com/darkspinnet/darkspin/issues/96) Apply Citadel plasma pool burning effects and damage to hero pets, with cleanup on exit, death, switching and despawn.
- [#97](https://github.com/darkspinnet/darkspin/issues/97) Fix /scale previews from combat-attribute-only updates to native object-scale updates, preserving baseline-based sizing, reset and rejoin behavior without overriding combat growth attributes.
- Add /god to toggle testing invulnerability across hero switches, including enemy and lava damage, and record its state in bug reports.
- Apply the client-authored elite HP bonus to /spawn captains, matching normal captain encounters.
- Add /scale visual previews for nearby enemy NPCs with radius and noun filters, reset support, party-wide presentation and exact preview values in bug reports.
- Allow /spawn in normal campaign and tutorial missions, and flag command-spawned NPCs in bug reports for all party members, including after checkpoint restoration.
- [#95](https://github.com/darkspinnet/darkspin/issues/95) Recognize recently acquired mission items when dropping them, restoring ground drops instead of only removing their inventory cards.
- [#95](https://github.com/darkspinnet/darkspin/issues/95) Accept Charging Brute and Grappling Pulsar secondary-attack pursuits so server movement continues alongside client movement.
- [#95](https://github.com/darkspinnet/darkspin/issues/95) Apply Charging Brute's client-authored charge speed multiplier through both approaches and restore normal speed on completion, cancellation and blockage.
- [#95](https://github.com/darkspinnet/darkspin/issues/95) Keep Charging Brute and Pouncing Stalker server movement on the prepared footprint-aware stopping profile instead of advancing toward the target's center.
- [#95](https://github.com/darkspinnet/darkspin/issues/95) Correct lobbed cloud projectiles from client wall-clock timestamps to server timestamps, matching the native client's existing simulation-time conversion.

### 2026-10-20

- [#94](https://github.com/darkspinnet/darkspin/issues/94) Clear Arboreal Might's attached effect, modifier and body scale when action recovery cancels its expiry.
- [#94](https://github.com/darkspinnet/darkspin/issues/94) Restore the client-authored reaction reset after enemy teleport hits so heroes do not remain stuck in the teleported animation.
- [#94](https://github.com/darkspinnet/darkspin/issues/94) Restore Char's client-authored pursuit for out-of-range basic attacks and include actor footprints in targeted range admission.
- [#94](https://github.com/darkspinnet/darkspin/issues/94) Allow Jinx's client-authored ground-targeted basic attacks without automatically selecting a nearby enemy.
- [#94](https://github.com/darkspinnet/darkspin/issues/94) Keep Healing Sprite stationary through its authored sting, release the animation after one second and resume following its owner.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Use the client clock for Tork's lobbed basic-attack projectiles so their flight starts at the correct client time.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Restore Vex's client-authored basic-attack hit effect when imported Lua omits its preloaded asset reference.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Allow Seraph-XS's Trapper Grenade to use a supplied ground target instead of requiring or automatically selecting an enemy.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Restore Auto Turret's client-authored placement pursuit, casting animation and muzzle effect.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Restore Attractor Bomb's sustained taunt effect and remove it when the bomb detonates or is destroyed.
- [#93](https://github.com/darkspinnet/darkspin/issues/93) Persist the native editor save's quoted DNA cost with the creature update, rejecting insufficient funds and rolling back the charge if saving fails.
- [#92](https://github.com/darkspinnet/darkspin/issues/92) Accept straight NPC movement through intermediate navigation portals instead of treating every portal crossing as a blocked route, while retaining checks against bends and off-route projections.
- [#92](https://github.com/darkspinnet/darkspin/issues/92) Restore Vampiric Leapers' client-authored jump packets, approach and retreat animations, airborne hitbox movement, and landing-only attack damage across all ranks.
- [#92](https://github.com/darkspinnet/darkspin/issues/92) Replace rank-scaled movement catalyst bonuses with client-authored fixed percentages and preserve the ordinary epic catalyst's authored attack-speed effect.

### 2026-10-19

- [#91](https://github.com/darkspinnet/darkspin/issues/91) Send an authoritative pose and stop when enemies return home instead of only a movement goal, preventing unattackable enemies from remaining at their old client positions.
- [#91](https://github.com/darkspinnet/darkspin/issues/91) Start NPC corridor movement once and send subsequent waypoint changes as goal-only updates, preventing repeated native locomotion resets and correction jumps.
- [#91](https://github.com/darkspinnet/darkspin/issues/91) Preserve navigation corridor waypoints during Hypno Mantis's secondary melee chase instead of redirecting straight toward the hero.
- [#91](https://github.com/darkspinnet/darkspin/issues/91) Match Ragetusk's server and client charge stopping distances, restore its authored approach and landing stages, and clear its speed bonus when pursuit loses its target or becomes blocked.
- [#91](https://github.com/darkspinnet/darkspin/issues/91) Apply Shade Drifter's charge speed bonus as the client-authored multiplier instead of a flat speed increase, including existing movement bonuses.
- [#91](https://github.com/darkspinnet/darkspin/issues/91) Use representable float32 movement steps near NPC attack range instead of rounding to no movement and repeatedly stopping and restarting pursuit.
- [#90](https://github.com/darkspinnet/darkspin/issues/90) Restore Botanical Tunneler's client-authored above-ground attack animation, hit timing and cooldown instead of entering underground travel during each attack.
- [#90](https://github.com/darkspinnet/darkspin/issues/90) Synchronize Ragetusk's charge with the client-authored movement-speed multiplier and restore its normal speed before the follow-up attack and on failure.
- [#90](https://github.com/darkspinnet/darkspin/issues/90) Admit movement from the sampled authoritative position instead of an obstructed client prediction, allowing bounded reconciliation without repeated start-position corrections.
- [#89](https://github.com/darkspinnet/darkspin/issues/89) Retain a validated approach point when obstacle-contact terrain projection is obstructed, reducing rejected movement corrections while preserving collision and connectivity checks.
- [#89](https://github.com/darkspinnet/darkspin/issues/89) Expand camera snapshot diagnostics with native follow anchors, interpolation state and cached transforms, and report the latest completed snapshot's fields instead of an earlier capture.
- [#88](https://github.com/darkspinnet/darkspin/issues/88) Restore client-authored pursuit and footprint-aware range admission for Jinx's thrown basic attack, preventing repeated out-of-range failures while its animation plays.
- [#88](https://github.com/darkspinnet/darkspin/issues/88) Register Dendrone respawns for every enemy damage death path and route them to the summon owner's session, preserving the authored respawn delay in co-op.
- [#88](https://github.com/darkspinnet/darkspin/issues/88) Consume repeated triggers for already-admitted horde encounters instead of attempting duplicate admission and disconnecting the player on the next gameplay poll.
- [#88](https://github.com/darkspinnet/darkspin/issues/88) Change Proximity Mine's trigger range from 20 to the authored 3.5 units, restore its explosion effect, and include placement and arming time in its timeout.
- [#88](https://github.com/darkspinnet/darkspin/issues/88) Restore Web Transfusion's five area-drain pulses, damage-based healing, full channel timer, beam and spark effects, and authored ending animation with interruption cleanup.

### 2026-10-18

- Add Borderless Mode in the game's graphics options, mutually exclusive with Full Screen Mode and preserving the selected resolution.
- Add Taskbar Overlay controls
- Remove custom resolution handling, limit Borderless Mode to window decorations, and change Taskbar Overlay from always-on-top positioning to the Windows taskbar API.
- [#86](https://github.com/darkspinnet/darkspin/issues/86) Change Resonance's basic attack damage bonus from raw defense ratings to converted, capped dodge and resist chances, matching its client-authored tooltip.
- [#80](https://github.com/darkspinnet/darkspin/issues/80) Restore client-authored pursuit for ranged support bursts, keeping the server hero alongside the client before the ability fires.
- [#80](https://github.com/darkspinnet/darkspin/issues/80) Keep Rezzers retreating toward their chosen flee point instead of redirecting into the hero during Ghostly Bolt recovery.
- [#80](https://github.com/darkspinnet/darkspin/issues/80) Approach reachable collider edges for walking clicks deep inside obstacles instead of repeatedly rejecting and correcting the hero.
- [#85](https://github.com/darkspinnet/darkspin/issues/85) Restore Hardened Mantle's damage-triggered effects and stack display, and increase its Overdrive damage reduction from 4% to 10% per stack.
- [#85](https://github.com/darkspinnet/darkspin/issues/85) Restore Lumin's Chain Lightning from a single impact to its authored beam and two chained damage jumps.
- [#85](https://github.com/darkspinnet/darkspin/issues/85) Apply the strongest nearby friendly Charge Field bonus and increase its critical-rating contribution from 50% to 75% during the source's Overdrive.
- [#85](https://github.com/darkspinnet/darkspin/issues/85) Stop Nightmare Vine root damage after mission completion, preventing inactive-zone errors from disconnecting players on the mission-complete screen.
- [#85](https://github.com/darkspinnet/darkspin/issues/85) Handle the client's lobby leave request with its native response and member-left notification instead of returning command not found.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Restore Chrono Blink's native teleport message so the client hero moves with the server position.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Keep completed melee damage and destructible destruction synchronized when movement interrupts an attack before its hit packets are published.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Enable client-authored pursuit for ranged basic attacks, preventing Krel and other pursuing projectile users from repeatedly rejecting reachable targets as out of range.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Remove Enrage's modifier, visual effect, size increase and damage bonus when failed-action recovery cancels its expiry timer.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Remove Pain Hounds from clients when failed-action recovery retires their server objects, preventing stationary summons from lingering after their timers are canceled.
- [#81](https://github.com/darkspinnet/darkspin/issues/81) Restore Ride the Lightning's client-authored target-based landing and damage against destructibles instead of rejecting selected targets using an unrelated cursor position.
- [#84](https://github.com/darkspinnet/darkspin/issues/84) Restore the Corruptor's second-stage target after resurrection instead of aborting the transition on its retained threat entry, allowing queued encounter cleanup and stage-two publication to complete.
- [#84](https://github.com/darkspinnet/darkspin/issues/84) Enforce Grappling Pulsars' client-authored pull cooldown across initial shots and pursuit recovery, and select their fast melee attack for targets already within reach.
- [#84](https://github.com/darkspinnet/darkspin/issues/84) Keep Destructor modifiers while removing the generic Elite nameplate affix from their spawn and reconnect packets.
- [#84](https://github.com/darkspinnet/darkspin/issues/84) Populate build 103's actual interlevel cinematic field, restoring the authored Corruptor epilogue and following planet presentations.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Spread health-obelisk and enemy capsule batches across client-authored shuffled navigation-projected rings instead of landing every capsule at the same point.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Deliver queued NPC spawns before starting recovered actions, preventing Nashira's entrance setup from arriving before her object exists and leaving her moving during the reveal.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Retire authored teleporter duplicates when loading or rejoining mission 1-1, retaining one server-controlled pad at each of its seven security teleporter locations.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Restore Twinblaze's client-authored first and second firing animations after its warmup for all heroes using the shared ability.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Keep Exploder Scarab fuse chases on the client's pursuit path instead of overwriting intermediate waypoints with the hero's position.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Preserve Destructor equipment drops' displayed item type, rarity, level and affixes when collected instead of replacing them with a deferred pickup roll.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Synchronize Lightning Juggernaut charge speed with the client's multiplicative speed modifier and replicate the charge template's actor-avoidance toggle, restoring normal movement afterward.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Give Magnetic Master's push and pull their separate client-authored cooldown deadlines, allowing a ready push during pull recovery and preventing early pulls after a push across all variants.
- [#82](https://github.com/darkspinnet/darkspin/issues/82) Restore the client-authored fade-out, two-second transfer delay and fade-in for campaign tunnel teleporters, with input locked and damage immunity during transfer.
- [#83](https://github.com/darkspinnet/darkspin/issues/83) Give saved gameplay appearances revision-qualified identities so players with the same account-local hero ID no longer share the wrong multiplayer model; keep template appearances distinct by hero noun.
- [#83](https://github.com/darkspinnet/darkspin/issues/83) Send the full hero roster once per loading session and use sparse progress updates afterward, preventing repeated co-op roster refreshes from restarting hero asset loading.
- [#83](https://github.com/darkspinnet/darkspin/issues/83) Place mission-end rewards, XP and daily bonuses in the recipient's actual multiplayer slot instead of always player 1, and calculate reward rarity using that player's medals.
- [#83](https://github.com/darkspinnet/darkspin/issues/83) Drain queued co-op animation and world updates on ordinary gameplay requests instead of waiting for a separate poll, while preventing duplicate batch delivery within the same request.

### 2026-10-17

- [#76](https://github.com/darkspinnet/darkspin/issues/76) Preserve displayed enemy and captain equipment drops when awarding them instead of rerolling their item type, rarity, level and affixes after pickup.
- [#77](https://github.com/darkspinnet/darkspin/issues/77) Restore normal walking speed when Beast Charge or another hero charge is interrupted or fails, preventing Savage's charge speed from persisting after the ability ends.
- [#78](https://github.com/darkspinnet/darkspin/issues/78) Fix editor items incorrectly showing Out of item by reading the correct live creature model and retaining native availability checks when model inspection is inconclusive.
- [#79](https://github.com/darkspinnet/darkspin/issues/79) Keep squad lists and saved hero assignments in stable slot order instead of moving the active squad first, so selecting squads 1, 2 or 3 deploys the matching lineup.
- [#74](https://github.com/darkspinnet/darkspin/issues/74) Make first tutorial completion and tutorial skip finish at Crogenitor level 3 with Blitz, Sage and one hero activation credit, preserving later progression on repeated completion calls.
- [#74](https://github.com/darkspinnet/darkspin/issues/74) Change hero activation rewards from selected milestones to one per Crogenitor level after the three tutorial heroes, restoring missing credits for existing accounts on profile load.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Correct Overdrive's malformed active-state packet to restore native glow, sound and HELIX activation/ending cues, and share active-state changes with co-op peers while retaining the six-second base duration.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Synchronize mission HUD core attributes and weapon damage with equipped hero stats instead of fixed placeholder values, preserve them during recovery, and align profile/combat defense and critical ratings with the client's Dexterity and Mind contributions.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Resolve movement clicks onto the connected stair or ramp surface instead of rejecting goals carrying the hero's previous height, preventing repeated movement corrections while preserving horizontal tolerance and obstacle checks across maps.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Restore all Electric Striker variants' client-authored eight-hit melee bursts and recovery before retreating, restrict damage to their short forward melee arc instead of teleport activation range, and prevent repeated approach blinks from replacing the attack.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Restore the client-authored source-object and target-point fields for all Maser Tank laser shots, replacing detached world-position effects with beams emitted by the attacking creature.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Prevent placing the same physical item twice from the editor palette by checking the live model and mirrored attachments, persist equipped-item usage, and reject incomplete or invalid loadout saves instead of silently dropping equipment.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Exclude unpurchased Parts shop offers and sold buyback items from the editor's functional and detail palettes, and require owned items for creature equipment responses and calculations.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Display Parts shop purchase prices as Cost instead of Sell Value while retaining normal owned-item and buyback valuations.
- [#75](https://github.com/darkspinnet/darkspin/issues/75) Expire buyback items two hours after sale, persist their deadlines across restarts, and remove expired or legacy undated sold items on the next inventory load without reusing their IDs.

### 2026-10-16

- [#73](https://github.com/darkspinnet/darkspin/issues/73) Add a Parts tab to build 103's DNA Converter with rotating server stock, single-item selection, purchases and native tab transition effects, keeping inventory images and tooltip queries intact.
- [#73](https://github.com/darkspinnet/darkspin/issues/73) Add persistent server-side Parts shop stock across all five genesis types, rotating 22–30 non-weapon offers every two hours by default with a configurable 5% green chance per offer capped at five greens, weapon-level pricing and one purchase per offer.
- [#73](https://github.com/darkspinnet/darkspin/issues/73) Add Fang compatibility for server-priced Parts shop offers in build 103, aligning tooltips, selection totals and purchase charges while allowing exact-DNA purchases and preserving normal resale and buyback valuations.
- [#72](https://github.com/darkspinnet/darkspin/issues/72) Restore Warp Totems' client-authored charge/discharge cycle, nearby random teleports and spatial effect events; replace generic explosions with their collapse effect and retain destroyed models across reconnects.
- [#72](https://github.com/darkspinnet/darkspin/issues/72) Replace Sinkhole's repeated hero teleports with directional movement influence, restore client-authored well timing and effect cleanup across co-op peers, and preserve NPC projectile speed changes under gravity.
- [#72](https://github.com/darkspinnet/darkspin/issues/72) Restore Hover Bots' client-authored circling, idle wandering and linked-beam damage, remove links when either bot dies without duplicate hits, and spawn selected campaign Hover Bots with at least one partner as a server encounter rule.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore Overdrive's initiation animation, 50% damage reduction, 20% attack-speed bonus, client-authored 40% cooldown reduction and status immunity; preserve charge through its windup and prevent switching or transferring its buffs to another hero.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Publish Sentry Drone deletion during action recovery and runtime cleanup so retired Meditron drones cannot linger and accumulate across hero switches.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore Kinetic Mine death-drop sector placement and flight timing, correct the explosion radius from 16 to 2.5 units, and retire owned plasma effects with the client-authored burst after the 5-second armed timeout.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore Contagion Pustules' client-authored disease burst to poison nearby enemies within 6 units for 6 seconds, using Life/Energy damage instead of a generic explosion hit.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore Scaldron plants' client-authored destruction bursts instead of generic Zelem explosions, immediately removing small plants and retaining large plants' dead models across campaign maps.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore security and red boss teleporter glows by replacing null-model effect anchors with their authored teleporter models, including campaign reconnect baselines.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Restore client-authored static blockers marked as dynamic walls, including Infinity's machinery collision boxes, using selected-layout footprints instead of oversized visual bounds.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Prevent Arcturus's delayed landing from revealing him after death, retire superseded attack callbacks at takeoff, and preserve Twin Laser's client-authored airborne endpoint path instead of snapping it to navigation terrain across all ranks.
- [#70](https://github.com/darkspinnet/darkspin/issues/70) Anchor Dimensionist's Slow Shield bubble and slowing field to the client-authored stationary object instead of the moving caster, restoring cast timing, rank-one visuals and independent field expiry across campaign maps.

### 2026-10-15

- [#71](https://github.com/darkspinnet/darkspin/issues/71) Retire opened obelisks' server collision at the client-authored physics-removal step and preserve that state across Continue and reconnects, preventing lingering blockers in the tutorial and campaign.
- [#69](https://github.com/darkspinnet/darkspin/issues/69) Restore ordinary campaign portals' authored box and sphere trigger geometry, including height, orientation and offsets, fixing narrow portals such as mission 6-4 that failed to transport heroes.
- Add Compact snapshots below the GitHub link in Send Report, moving completed snapshot ZIPs into numbered bundles capped at 25 MB in the background, dimming the button while running and showing a checkmark on success, while retaining originals if packing fails or a source changes.
- [#68](https://github.com/darkspinnet/darkspin/issues/68) Preserve SRS-42's confirmed regular-missile collision target in its explosion damage, fixing direct hits discarded when a destructor or other large enemy's center lies outside the blast radius.
- [#67](https://github.com/darkspinnet/darkspin/issues/67) Allow full, unlocked legacy campaign squads with an unassigned category to enter missions as advertised by the client account response, and identify specific squad validation failures in loading logs.
- Name bug and launcher report ZIPs as message-location-version-timestamp using mission levels or client-reported Arsenal, Navigation and Editor locations, retaining known levels during partial diagnostic failures and using unknown-level when unavailable.

### 2026-10-13

- [#66](https://github.com/darkspinnet/darkspin/issues/66) Remove Menace Weed's healing aura when healing ends or the enemy dies, restoring client-authored effect cleanup across all ranks and captain variants.
- [#66](https://github.com/darkspinnet/darkspin/issues/66) Prevent equipment pickup failures from selecting categories whose compatible catalog items are outside the rolled item-level range, across hero families and campaign maps.
- [#66](https://github.com/darkspinnet/darkspin/issues/66) Prevent Pterodyne's interrupted stealth approaches from retaining overlapping modifiers whose delayed expiry reveals a newer cast, across its ranks and captain variants.
- [#66](https://github.com/darkspinnet/darkspin/issues/66) Restore Necrodactyl's higher-rank attacks from rank-one values to client-authored cooldowns of 2.5/2 seconds, projectile speeds of 15/20 and direct damage of 2/3 across campaign maps.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Send NPC pursuit and strafing along the server's navigation waypoints and reconcile their physical pose at movement stops, addressing enemies stuck behind obstacles while their server hitboxes advance.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Restore Caustic Stingers' Homing Swarm attack range from 22 to the client-authored 35 and projectile travel from 28 to 40 across campaign variants.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Improve Sync Snapshot identity recovery from retained movement samples in the same session and zone, and distinguish removed trigger objects from missing identity mappings.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Restore Gravity Storm's enemy lift, slam, get-up and interrupted-drop animations, synchronize its channel bar and storm effect position, and preserve damage at landing with control ending after the authored recovery.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Restore Healing Sprite's sting animation and healing impact with the client-authored three-second cadence, replace snapping with smooth pet following, and synchronize its health and effects with co-op players while retaining the existing heal amount.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Restore Sleeping Cloud's six-second channel bar, keep its caster stationary throughout the cast, and finish with the authored relax animation and sleep-field cleanup.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Stop replaying Sporogenesis's activation cloud on every healing tick by emitting one caster-bound effect, preserving the existing healing amounts and timing.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Restore Tork's Toxic Spores projectiles and poison pools when aiming at empty ground within attack range, and let their poison affect hostile enemies regardless of which co-op hero they target.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Keep Shielded Grenadiers stationary during shield setup, active stance and teardown; use grenades as their normal attack and reserve shield bash for nearby frontal targets across all ranks and captain variants.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Fix mission 5-3 Return disconnecting gameplay while preparing the 5-4 preview by excluding unresolved marker-set references from layout selection across campaign maps, while preserving valid empty variants.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Fix Overdrive activation crashes by sending its ability identity and authored cast timing instead of the hero object ID, and synchronize its active meter through expiration.
- [#65](https://github.com/darkspinnet/darkspin/issues/65) Start campaign missions with empty Overdrive and replace XP-scaled charging with 5 energy per minion and 20 per non-minion, filling the meter after 84 ordinary kills before equipment bonuses.

### 2026-10-11

- [#64](https://github.com/darkspinnet/darkspin/issues/64) Restore Pyro's client-authored fire-breath damage, reach, cone angle, area descriptor and rank cooldowns across all missions instead of the inflated server profile.
- [#64](https://github.com/darkspinnet/darkspin/issues/64) Correct Overdrive capacity from 100 to the packaged 420 so the client can reach charged state, and restore the packaged 70-per-second drain for activation duration and tutorial unlocks.
- [#64](https://github.com/darkspinnet/darkspin/issues/64) Protect heroes from damage during switching and deployment, and move nearby-enemy knockback from arrival start to the client-authored landing time with its authored radius.
- [#64](https://github.com/darkspinnet/darkspin/issues/64) Restore revived enemies to their boss-wave roster so subsequent hits publish their death correctly and the mission waits for them to be defeated; prevent delayed resurrection from reopening a completed arena.
- [#64](https://github.com/darkspinnet/darkspin/issues/64) Restore omitted server-owned tree scenery at its authored placements across campaign maps, including Spectral Forest's yellow trees, while preserving client-owned trees and sharing the restored scenery with co-op and reconnecting players.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Add a Boss Spawning accordion to launcher Server Settings with saved controls for opening adds per anchor, adds alongside Illust and captain-entry delay; changes apply to new missions and are included when sharing settings to GitHub.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Include difficulty-eligible, horde-legal special enemies alongside minions in captain-arena waves across campaign maps, restoring candidates such as Hasters, Decelerators and Invincitrons that were excluded from boss adds.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Resolve hero movement destinations inside static blockers to nearby walkable contact points instead of repeatedly stopping and snapping the hero back, while retaining collision and navigation limits.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Initialize the native remote-NPC partial movement goal for pursuit, retreat and other movement commands, preventing enemies from remaining at spawn on the client while their server hitboxes advance and then snapping forward when attacking.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Align Chrono Striker retreat stopping distance with the client Flee script and native footprint calculation, and send fixed-point retreat stopping distances so enemies do not overshoot their server position before attacking.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Restore Space Barracuda blink landing selection from a preferred rear flank to client-authored random points around the target, checking terrain reachability from the Barracuda and rejecting excessive edge projection.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Reconcile predicted movement from the incoming hero during deployment instead of silently discarding it, preventing client/server position drift while switching heroes.
- [#63](https://github.com/darkspinnet/darkspin/issues/63) Align NPC object pursuit and redirects with the native target-center goal and separate stopping distance, correcting premature client stops that can lead to drift and visible position corrections for Reparatrons and other enemies.
- [#57](https://github.com/darkspinnet/darkspin/issues/57) Preserve both Exploder Scarabs and Robo-Bombers in Uranium Heights' authored first-run roster instead of replacing Scarabs after the mission preview is selected.
- [#57](https://github.com/darkspinnet/darkspin/issues/57) Change campaign enemy previews from the hard-coded 1-1 list and mixed configuration pools to the selected gameplay minion/special roster, preserving authored first-run enemies and excluding captain equivalents.
- [#59](https://github.com/darkspinnet/darkspin/issues/59) Correct rejected hero movement through the native local-player physics and locomotion receivers, preventing persistent position drift reported alongside tutorial camera-follow failures and keeping co-op peers aligned.
- [#59](https://github.com/darkspinnet/darkspin/issues/59) Initialize Blitz Alpha and Sage Alpha before authentication so completing the tutorial, including with `/victory`, leaves them available in the Arsenal; repair missing starters on existing profiles at login.
- [#59](https://github.com/darkspinnet/darkspin/issues/59) Improve static-obstacle detours on narrow walkways by searching connected navigation-edge points when box-corner routes fail, addressing movement rejection before the tutorial boss teleporter.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Extend Sync Snapshot packet history from 30 to 60 seconds for snapshots and attached bug-report diagnostics while retaining the 30-second automatic capture interval.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Restore Helix's first-campaign planet-reinfection narration during Continue navigation by publishing completed progression before the client checks the offered planet's voice cue.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Fix equipped heroes entering missions with base health and energy by applying the client-authored Strength and Mind resource bonuses for Sage Alpha and all other heroes.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Prevent delayed NPC actions, target updates, and join snapshots from restarting defeated enemies or recreating their live models after death.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Give valid movement priority over an active melee swing by cancelling its pending hit and held repeat, and prevent targetless player melee inputs from automatically selecting a nearby enemy.
- [#60](https://github.com/darkspinnet/darkspin/issues/60) Fix enemy attacks gaining extra reach at impact by preserving authored ability ranges instead of applying footprint and stopping-distance adjustments twice.
- [#61](https://github.com/darkspinnet/darkspin/issues/61) Fix attacks sticking immediately after a hero switch by replying to attacks blocked during deployment so the client clears their pending action state.
- [#61](https://github.com/darkspinnet/darkspin/issues/61) Prevent queued damage feedback from restoring a defeated enemy's earlier health, fixing exploding enemies appearing to return after death for players and co-op allies.
- [#61](https://github.com/darkspinnet/darkspin/issues/61) Fix blue and green obelisk hover effects surviving interaction by attaching them to the client object so the authored effect-removal request can stop them.
- [#61](https://github.com/darkspinnet/darkspin/issues/61) Change NPC pursuit redirects from goal-only updates to complete movement commands, preserving client path waypoints and refreshing movement state and stopping distances to address enemies stalling and snapping during combat.

### 2026-10-07

- [#58](https://github.com/darkspinnet/darkspin/issues/58) Add a Wine Runtime option to the launcher Config tab that detects the system Wine, Lutris, Heroic and Bottles Wine builds, Steam Proton and Proton-GE, and starts the game with the selected build in its own launcher-owned prefix.
- [#58](https://github.com/darkspinnet/darkspin/issues/58) Fix Wine Runtime scans skipping Wine and Proton installations linked through directory symlinks.

### 2026-10-06

- [#56](https://github.com/darkspinnet/darkspin/issues/56) Restore Polaris's higher-rank Mark of Zelem cast, thirty-second target mark and reticle cleanup.
- [#56](https://github.com/darkspinnet/darkspin/issues/56) Restore Merak's higher-rank dynamic plasma geysers, accelerating spawn cadence, entry-triggered burning, co-op publication and cleanup.
- [#56](https://github.com/darkspinnet/darkspin/issues/56) Change Orcus's Consume from a nearby-servant opportunistic action to one activation at each authored health threshold, with rank-specific servant rings, following, repeated channel/eat cycles and individual healing; correct normal servant spawning from staggered births to one contact-frame batch.
- [#56](https://github.com/darkspinnet/darkspin/issues/56) Correct Arcturus's minion spawn chance from 20% at every rank to the authored 20%, 25% and 30% progression.
- [#55](https://github.com/darkspinnet/darkspin/issues/55) Fix empty mission 1-3 boss arenas and the same callback-slot mismatch on other boss triggers by resolving the authored boss callback instead of stopping at its event-only entry.
- [#55](https://github.com/darkspinnet/darkspin/issues/55)  Fix empty mission 1-3 boss arenas and the same callback-slot mismatch on other boss triggers by resolving the authored boss callback instead of stopping at its event-only entry.
- Fix repeated attacks retaining an old facing by applying captured turns to the controlling client as well as observers, and prevent delayed projectile releases from resetting a newer attack animation.
- Fix blue and green obelisks rejecting interaction by checking reachable contact beside their collision bounds instead of requiring their centers to be walkable.
- Fix post-tutorial heroes appearing locked by refreshing the owned roster, granting Blitz Alpha and Sage Alpha by default, and preserving the third-hero activation credit across duplicate completion calls.
- Correct elite minions from +75% health, +50% damage and +25% size to the client-authored +400%, +150% and +50%, including Mutation Agent promotion and co-op presentation.
- Group Ally Alert controls into a collapsible section with a scrollable settings area in the Server Rules dialog.
- Move Server Rules into a dialog opened from Config and add Share to GitHub with the displayed settings in a TOML code block.
- Move ally-alert tuning from manual configuration edits to live launcher controls backed by server.toml, with section versions that reset outdated overrides to validated defaults.
- Match Reparatron's client-authored repair selection: prioritize eligible friendly Cyber corpses, exclude fading and critical-hit deaths, and share the two-second failed-roll block across co-op ownership changes.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Add configurable NPC ally-alert propagation for nearby idle enemies, with authored range scaling, bounded relay depth, and optional diagnostics for gameplay comparisons.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Restore Reparatron's client-authored approach, repeated repair and revival animations, shared co-op repair stacks, corpse-timer refresh and revived enemies' return to combat.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Fix hero projectile muzzle offsets changing shot direction, preventing close cursor shots from pitching downward and preserving the client-authored spread for Krel and other ranged heroes.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Fix hero projectile muzzle offsets changing shot direction, preventing close cursor shots from pitching downward and preserving the client-authored spread for Krel and other ranged heroes.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Restore Magnetic Master variants' client-authored rank-dependent pull ranges and push/pull cooldowns, and use their current movement attributes during pursuit.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Restore Magnetic Master variants' client-authored rank-dependent pull ranges and push/pull cooldowns, and use their current movement attributes during pursuit.
- [#53](https://github.com/darkspinnet/darkspin/issues/53) Enable automatic Sync Snapshots by default and keep automatic captures silent in chat, while preserving explicit `/ss` command feedback.
- Include a fresh Sync Snapshot with automatic capture history in `/bug` reports when `/ss` auto mode is enabled, recording capture failures without blocking the report.
- Fix Dendrones and other combat pets repeatedly chasing instead of attacking by keeping pursuit destinations inside the hit-range acceptance margin.
- Improve sync reports by sampling companions at capture time and including their active owner-follow goal, speed, and remaining travel time instead of comparing stale committed positions.
- Fix enemy strafing desync by refreshing movement speed from current authored attributes and Swift, haste, and slow effects instead of retaining an older attack speed.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Fix heroes moving toward enemies while attacking by matching the client's captured-point facing command instead of sending a pursuit target.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Fix Exploder Scarabs repeatedly restarting instead of exploding when arming and movement processing occur in the same clock tick, preserving their authored 1.54-second fuse.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Keep Electron Sphere's lightning target budget for living hostile enemies instead of consuming it on allied or unpublished objects.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Fix ranged attacks briefly refusing to fire near enemies by using the client-authored actor footprints for attack range checks, matching the existing melee path.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Restore the client-authored blue loot-obelisk and green health-obelisk hovering effects, with shutdown on use and consumed-state cleanup on co-op rejoin.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Fix captain and elite HUD presentation from unrecognized object IDs to authored NPC affix references, restoring elite name colors and affix descriptions on spawn and rejoin.
- [#52](https://github.com/darkspinnet/darkspin/issues/52) Restore the Horde incoming warning for live miniboss arena waves, including Illust's opening waves, and broadcast it to co-op players without replaying it on rejoin.
- Honor authored captain affix difficulty bands instead of applying every band together, preserving explicit paired affixes such as Illust's Swift and Swift Aura.
- Restore Swift's movement-speed bonus and Swift Aura propagation to nearby friendly enemies, with non-stacking overlap, departure/death cleanup, and synchronized co-op/rejoin state.
- Fix the 1-1 boss failing to appear by resolving its trigger-owned spawn anchor and selecting its named captain from the boss roster instead of the lieutenant pool.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Restore Voltroid's discharge beam on the shared attack-impact path, using the authored visual strength for its charge count.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Restore Terminal Haven's scenery fire vents and plasma-pond damage through shared hazard handling across selected campaign layouts.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Fix Gravity Well leaving pulled enemies floating by resetting their reaction at landing before the authored recovery ends.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Restore Shielded Grenadier's frontal shield-bash damage and animated knockback, and allow field and periodic damage through its directional shield while retaining special full-immunity shields.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Restore authored static collision blockers around Infinity mining machines so movement routes around them instead of passing through them.
- [#51](https://github.com/darkspinnet/darkspin/issues/51) Fix stuck Phantom Charge and Shade Drifter movement by preserving client navigation agents, and retire charge poses after completion or interruption without resetting newer actions.

### 2026-10-05

- Remove reflected request text from HTTP URI errors and prevent untyped traced responses from being interpreted as HTML.
- Restore factory fire vents with repeated warning, eruption and hero damage cycles, synchronized across co-op players.
- Change Laser Tank from cast-limited beams to persistent simultaneous laser zones with client-authored rank limits and cleanup.
- Restore factory pipes' enemy-damaging explosions and persistent wrecks, and fuel canisters' authored blast and burning chain reactions.
- Restore Exploder Scarab's timed accelerated chase and explosion, and apply a three-second daze that blocks actions while allowing slowed walking in solo and co-op.
- Restore selected Citadel plasma ponds' authored burning status, effect and damage while heroes stand in them, including stationary contact and co-op presentation.
- Change Phantom Charge from walking around enemies to the client-authored flat slide through them, restoring collision when the charge ends or is interrupted.
- Restore Gravity Well's pull to scaled footprint contact and Kinetic Wave's animated knockback, preventing enemy pursuit from interrupting their displacement.
- Restore Essence Volley's firing and ending animations across heroes, and extend untargeted projectiles from cursor distance to the authored 25-unit travel budget.
- Correct Grappling Pulsar's Puller follow-up from projectile travel plus pull duration to its authored 1.25-second release, and require footprint contact for each Fast Swipe hit.
- Correct Protoplasm's attack pauses from the full OozeGrow cooldown to its animation release, keeping growth on an independent cooldown, and restore the authored OozePassive green drip effect.

### 2026-10-04

- Remove logged-out profiles from lobby rosters, preventing a crash when a deleted Crogenitor is recreated with the same name.
- Fix Uranium Heights (4-1) failing before heroes spawn by resolving Robo-Bomber replacements from the full noun catalog instead of requiring them in the selected agent pool.
- Keep tutorial arena progression in its wave controller instead of repeatedly attempting to spawn an unavailable campaign boss.
- Align the tutorial horde's western spawn point with the position accepted by the client, preventing enemies from starting several units away from their server position.
- Sample the local hero's retained movement at capture time in Sync Snapshots, avoiding false position discrepancies from stale command-time coordinates.
- Fix tutorial obelisks and other equipment drops failing because temporary Blitz and Sage lacked their loot-selection identity.
- Prevent stale attack cursor positions from relocating idle enemies and causing client/server desynchronization.
- Prevent duplicate Health full and Power full notices when movement commands recheck capsule contacts already processed by movement polling.
- Fix Infectors, Quadra, Shocker and other projectile enemies becoming idle after a stun or chase, and restore the related energy-buff chase continuation.
- Stop and resume enemy pursuit on clients when stun, sleep, root or zero movement speed pauses it on the server, preventing enemies from walking away during crowd control in solo and co-op.
- Honor authored invisible enemy starts and alternate visible idles across campaign variants, restore entrance animations, and retain reveal state across co-op rejoin and Continue.
- Keep tutorial enemies hidden until their teleport entrance reveals them, preserving pending reveals across rejoin and interrupted entrances.
- Correct Seraph-XS and other hero variant profiles showing Jinx's name and description by resolving localization keys within each hero's authored text table.
- Restore Toxicactus's authored destruction event and 0.2-second removal timing instead of the generic scenery explosion.
- Correct HELIX return-to-planet narration from one-mission-late assignments to the authored campaign stages, and select the next mission's narration on the post-mission screen.
- Change Destructor equipment drops from six fixed points to client-derived party-scaled attempts and shuffled expanding rings with navigation checks, retaining authored catalyst eligibility.
- Advance unanswered post-mission Continue/Rewards countdowns to rewards for the party when time expires, preserving the remaining time across repeated voting-screen requests.
- Restore Plasmatic Seed's plasma explosion and Necrotic Plant's bursting effect from their authored death scripts, replacing the machinery explosion and missing burst with correctly positioned effects and deletion timing.
- Correct Cryos geysers from disappearing ice debris to persistent opened vents that erupt after being broken, with owner-bound warning audio, authored burst orientation and restored vents on reconnect.
- Restore loot and health obelisks across campaign maps from authored component placements, preserving seeded variants, use limits and noun-inherited reward budgets without requiring nonexistent event-script bindings.
- Change campaign horde and boss activation from immediate radius checks to authored trigger shapes, party-entry requirements and wait times, preserving unfinished persistent waits across checkpoints and preventing early boss fallback activation.
- Stop spurious "Objective 00:02" arrival notifications by removing the forced HELIX introduction that incorrectly announced the mission timer.
- Restore Herbipod detection from the shortened 5/7/9-unit aggro ranges to their authored 19/20/21-unit perception ranges, consistently across visibility, acquisition, and retargeting.
- Correct campaign enemy composition from shifted science fields and fixed map rosters to the client's authored auxiliary science fields and per-section enemy choices.
- Prevent delayed miniboss admissions from replacing an active or completed encounter and spawning its enemies again.
- Restore miniboss opening enemies at authored arena spawn points before the captain appears, including Catalyst and Overdrive tutorial arenas.
- Restore the correct miniboss phase when reconnecting during the wave transition or after the captain appears.
- Change ordinary lieutenant population from captain variants to the authored special-enemy roster, preserving separate captain and boss encounters.
- Stop NPC movement at the last accepted position when pathfinding fails instead of advancing through blocked terrain and accepting false attack arrivals.

### 2026-10-03

- Restore Nashira's scripted entrance facing, correct Polaris's teleport center and orientation, and prevent interrupted boss callbacks from applying stale movement or activation.
- Complete distant pickup commands on arrival without requiring a second click, canceling retained pickup pursuit when movement changes.
- Limit each capsule drop batch to one resurrection capsule so consuming it does not expose an overlapping spare.
- Keep /kill processing after an owner's defeat also defeats its owned NPCs, skipping those stale batch targets instead of aborting publication.
- Use authored NPC loot budgets and client-backed co-op equipment/catalyst attempt counts, replacing fixed budgets, ordinary drop-chance pity, and guaranteed ordinary boss equipment.
- Choose health and power capsules using the whole co-op party's squad resources, with a separate selection RNG preserved across checkpoint restores.
- Remove inflated Gravitic DNA and capsule overrides, and match client rounding when calculating capsule drop budgets.
- Use authored DNA drop chance and minimum stage, reducing ordinary drops from 50% to the installed 25%.
- Reduce health obelisks from four or five capsule batches to one authored batch, and use each enemy's authored challenge for capsule drop budgets.
- Collect landed capsules and DNA while standing still, retain pickups crossed in large groups, and prevent premature collection after teleporting.
- Keep aura status effects synchronized across co-op clients when a scan fails or the caster leaves, and queue removals before reusing modifier handles.
- Preserve capsule and DNA pickup messages when a later operation fails, including full-resource notices and accepted DNA balance updates.
- Prevent persistent aura failures from refunding already activated casts or overwriting later power changes; refund failed startup only once.
- Make Time Bubble slow shared co-op projectiles and preserve the slow until the last overlapping bubble releases them, without overwriting other speed changes.
- Prevent late drain and Gravity Storm failures from refunding activated casts or overwriting newer power changes; refund failed unpublished admission only once.
- Apply projectile freeze and destruction across co-op players, including Arcturus missiles, with ordered projectile and effect cleanup.
- Let shared freezes expire after the caster disconnects or switches heroes while preserving later overlapping deadlines.
- Remove interrupted drain and Gravity Storm effects for co-op allies and prevent canceled callbacks from recreating them or applying damage.
- Preserve existing projectile freezes and movement when another freeze fails to initialize, and retain updates for earlier successful freezes.
- Preserve charge-applied statuses across later actions, expire each at its own deadline, and remove statuses and attached effects reliably for co-op allies on departure.
- Prevent an expired charge effect from resetting a newer hero animation, and keep charge-release command responses private to the caster.
- Expire transferred buffs and temporary maximum-health bonuses after caster disconnects, and show their removal to co-op allies.
- Keep an admitted pet charge running after the hero's impact when the hero starts another action, while canceling stale pet movement safely.
- Remove failed hero and enemy projectile flights from co-op clients, with ordered cleanup of remaining freeze effects.
- Detect teleporter crossings between movement polls while preventing false crossings after teleports or hero changes.
- Stop enemies' old attacks and lingering laser beams when pulled, and leave their pose and attack unchanged if pull setup fails.
- Restore companions' ongoing follow movement on reconnect and publish their final position to co-op peers.
- Restrict allied healing and transferred buffs to active participants and their current companions, excluding players in results, reconnect or disconnected states.
- Prevent stale companion pursuit callbacks from moving pets or canceling newer pursuits after teleport, replacement or death.
- Restore companion maximum health and active enrage size changes on reconnect without replaying healing or restarting effects.
- Restore remaining active and squad-support ability cooldowns after reconnect without restarting their timers.
- Restrict Sage's Dendrone attacks and pursuits to that player's current summons so allies' pets keep their own targets and cooldowns.
- Make qualifying allied hits wake Sleeping Cloud targets and remove the matching sleep effects for all players in the zone.
- Retain Field Medic's first transferred companion buffs in session tracking so their expiry can remove the buffs and release their modifier instances.
- Refresh surviving squad portraits and clear client deploy cooldowns after a hero dies, and handle death selection as an immediate replacement instead of a voluntary swap.
- Stop active security and boss teleporter effects when enemies block the pad, prevent duplicate portal loops, and refresh their displayed state after reconnect.
- Make enemy cleanses remove physical vulnerability and its extra physical damage taken.
- Calculate shared health and power capsule bonuses per receiving player, and exclude disconnected, reconnecting or finished players from capsule and DNA sharing.
- Cancel Fire Tempest pet shots still winding up when the pet teleports, then resume targeting from its new position after the existing cooldown.
- Change security teleporter enemy detection from a 4.8-unit estimate to the authored 20-unit radius, excluding allies and enemies explicitly hidden from security checks.
- Restore 1-2 boss progression after the red portal by honoring the authored four-second arena trigger and publishing the encounter to all players.
- Show still-active allied Trees of Life after reconnect using their retained objects and original simulation expiry, without replaying growth, costs, cooldowns or healing.
- Audit selected campaign layouts with per-section population counts and fixture identity, transform, and load/rejoin takeover logs.
- Remove Tree of Life reliably for watching allies when its caster beams out or disconnects, clear retired tree state before rejoin, and prevent late cleanup from affecting a replacement tree.
- Restore mission 1-2 enemy spawn candidates by reading authored marker sections before falling back to marker-set filenames.
- Fix the Gravitic Stabilizer debuff visual lingering after leaving its shield by using the client's one-based effect slot for attachment and removal.
- Fix Return to Ship retries after an interrupted victory by reusing the saved XP receipt and preparing the next-mission preview before committing XP.
- Fix Return to Ship disconnecting during the next-mission preview when horde markers lack an agent pool; use the mission's minion roster for horde and boss adds.

### 2026-10-02
- Change campaign melee impacts from a fresh distance veto to authored start-range movement grace, retained multi-hit arcs and hostile fallback selection; use native footprint overlap at arc edges and publish the selected victim through the normal damage path.
- Change hero, NPC and companion melee admission, pursuit and hit-arc radii from legacy physics fallbacks to authored noun footprints and live object scale, completing noun mappings and preserving separate projectile geometry without requiring navigation meshes.
- Fix content.db import failures by passing the build context into combat, weapon, and spike resource readers.
- Track content.db import stage durations, index resource identities before projections, reuse bounded package readers, and remove unused duplicate raw resource blobs while retaining Lua and navigation payloads.
- Fix campaign startup going black when a seeded zelems_1 layout has no obelisks by replacing the legacy fixed-count requirement with the authored selection.
- Use each Orcus servant's complete authored, difficulty-adjusted NPC profile in place of the hard-coded stat scaffold, including defenses, AI graph and drop metadata.
- Apply Merak's authored rank thresholds of 15%, 10% and 5%, retain accrued damage at equality, and spend earned add budgets before capacity limiting.
- Fix content.db verification from requiring all catalyst noun definitions to equal the 192 drop candidates to checking candidate coverage while retaining additional authored definitions; advance the import recipe to 88.
- Recover percent-named AI conditions from exact authored graph references during content.db import, preserving spaces and punctuation and rebuilding older imports with recipe 87.
- Change catalyst pickup, movement and removal from contiguous slot limits to the native grid unlock order, preserving tutorial gates and saved and replicated slot identities.
- Share Nashira's 12-fiend budget across the original and duplicates through explicit passive membership, removing the separate fiend cooldown and preserving registration, rollback and owner teardown across checkpoints.
- Resolve Nashira fiend stats, AI and loot metadata from the full rank-selected child noun profile, preserving run scaling and diagnosing missing definitions.
- Resolve teleport endpoints from all seeded selected marker definitions instead of filtered director placements, preserving full IDs, later-selected duplicate overwrites and missing-destination behavior.
- Retain authored catalyst noun modifier identity and line-bonus tuning in content.db, exposing both to pickup and effect consumers without changing current effect calculations.
- Route campaign named events by full simulator event hash across selected live listener owners, retaining duplicate subscriptions, empty dispatches and native swap-removal on owner destruction.
- Separate scaled actor navigation footprints from unscaled noun spawn radii, retaining actor navigation layers across movement and restore while preserving combat footprints.
- Retain authored NPC AI graphs and gambit overrides, initialize the first start phase without RNG, and preserve node/gambit cursors through version-6 checkpoints without inferring phase execution behavior.
- Select navigation layers from imported NavPower tuning radii with the native backward scan, including oversized actors and the Arena radius cap.
- Use party completion and imported campaign bounds for support, catalyst and overdrive tutorial activation, rechecking unbeaten players at mutation time and resolving the triggering player�s current hero after the authored waits.
- Expire shared catalyst and orb pickups from their original zone deadline, stop cleanup at zone completion, and prevent reconnects, full-inventory hops or delayed collection from extending pickup life.
- Use the shared simulator RNG for native Lua random bounds and float32 draws, preserving equal-bound draws and correcting Corruptor portals from one-or-two attempts to one.
- Filter generated equipment catalogs by native slot/science intersections, inclusive item levels and rarity flags, selecting affixes from the chosen base item science mask instead of hero class/science.
- Land ordinary loot from elapsed lob duration at the exact destination with zero movement, retaining flight state for shared pickup validation and rejoin while preserving projectile collision locomotion.
- Require the imported equipment-enable setting and equipment category mask before NPC or object equipment RNG draws, preserving independent drop categories and explicit developer guarantees.
- Reject unsupported ordinary equipment rarities before world registration or presentation and on rejoin, preserving inventory and unique reward ground drops through explicit server policies.
- Preserve native ground-only flight flags for orb, DNA and equipment drops while keeping ordinary catalyst flight flags false.
- Calculate equipment levels from authored LootPreferences and explicit boss source context instead of granting every fourth mission a boss bonus, preserving unique-rarity and Cash Out chain adjustments.
- Let same-position loot drops hop vertically with the recovered lob fallback, and serialize adjusted height for upward destinations.
- Preserve next-stage reward previews when a campaign chain ends, using the separate continuation limit to force Cash Out at terminal stages and the five-planet server cap.
- Reproduce catalyst level and noun selection with configured campaign minor counts, authored-order float32 draws and cumulative weights, preserving empty-pool draws and no-pickup tails with explicit server pity policy.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Resolve spawned NPC affix modifiers from imported asset names and stored IDs instead of synthesized names, correcting Spiky and persistent-aura bindings while preserving explicit parent/child co-occurrence.
- Separate NPC perception queries from acquisition, using authored aggro/alert ranges and an owner-centered pet offset derived from level yaw and retained across restore.
- Show catalog asset and source identities for levels and selected marker sets in map diagnostics while keeping authored layout reference order.
- Separate ordinary catalyst drops from tutorial attempts, rejecting stages below the minimum before the chance draw and selecting once without a stage clamp or extra guaranteed roll.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Change campaign resurrection capsules from picker-only full-squad restoration to each eligible party member's first fallen slot, using authored recovery fractions and recipient orb effectiveness with party rollback and ally resource publication.
- Fix catalyst pity from a maximum 1% chance to percentage-point boosts and a guaranteed chance roll after 55 misses, preserving native truncation and explicit zero overrides.
- Separate NPC loot and XP suppression, retain loot-only resurrection and Doppler clone flags, preserve both Nashira duplicate flags, and allow ordinary summons to reward independently of encounter cleanup.
- Preserve packaged catalog order when selecting campaign equipment bases, prefixes, and suffixes, appending entries without catalog ordinals after authored entries.
- Gate campaign equipment drop categories by authored mission-stage minimums instead of account level, unlocking feet at stage 9 and graspers at stage 17 while preserving item-level checks.
- Select a second prefix for epic campaign equipment with repeated distinct-index draws, retaining duplicate prefixes when the eligible pool contains one entry.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Resolve interactable zero challenge budgets from authored noun definitions instead of ability-specific 500/100 defaults, preserving whole marker overrides and nonzero budgets.
- Carry authored noun-category IDs into spawn metadata and validate loot creation and rejoin projections against native categories, keeping DNA and equipment payloads explicit.
- Reject incomplete generated campaign equipment before world pickup or inventory publication, preserving the selected rarity and base item when catalog definitions are missing.
- Unlock campaign weapon implicit stats from signed item-derived campaign stages and the first authored weapon owner, preserving Arena weapon calculations.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Move equipment winner selection, materialization, and collection from pre-wait selection and 400 ms grants to the 100 ms commit boundary, starting the picker animation immediately and retaining release at 400 ms.
- Calculate item stat bonuses from positive combined affix attributes instead of including standard slot stats, preserving signed cancellation and float32 addition order.
- Preserve native item-price float32 boundaries, signed truncation, and integer increment rounding when calculating new prices, retaining invalid-value fallback and overflow saturation.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import complete marker and noun interactable definitions, preserving ability and emitted-event slots while removing false listener subscriptions.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve authored combatant death-event bindings separately from noun combatant admission, including non-combatant scenery definitions.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import marker spawn triggers and ordered event listeners from reflected records, preserving geometry, timing, flags, callback slots, hashes and overrides instead of guessing from strings.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve noun pickup triggers and event listeners in content.db, and expose authored resurrection health fractions with a separate missing-property fallback.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import NPC affix definitions with modifier mappings and parent/child links, and preserve captain-affix difficulty bounds through structural class decoding.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Allow server startup with authored affixes whose eligibility lists are empty, preserving their identity and stats while requiring nonempty category matches during selection.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Validate asset-catalog links from authored entries to packaged resources, allowing uncataloged package assets during content preparation.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve finite authored noun bounds with reversed endpoints in content.db instead of rejecting shipped assets during content preparation.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix content preparation when a marker's noun-shaped name differs from its noun reference, keeping adjacent component bindings out of the marker count.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix content preparation for marker sets with adjacent component bindings and repeated noun-name references, preventing spurious extra markers.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix content preparation for affixes with modifier-grant or ability-improvement arrays by decoding their complete reflected tails.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import the campaign minor-stage count and recipient sidekicking settings into content.db, exposing validated reward tuning with separate authored values and native defaults.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix content preparation for teleporters with custom marker names by reading both authored references before their component data.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import ordered asset identities, DNA reward properties, affix slot eligibility, and every noun's lifetime and projectile-definition presence into content.db with source provenance.
- Prefix errors copied from the launcher with the Darkspinner version.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve authored movement tuning, door interaction inputs, generic teleporter definitions and the packaged equipment-drop gate in content.db, retaining absent definitions and settings.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Allow launcher content preparation to retain unresolved noun AI references instead of rejecting shipped nouns whose AI definition is absent.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Expose navigation-obstacle inputs for every noun in content.db, including unnamed resources and nouns without NPC classes, while preserving authored enums and bounds.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix launcher content preparation by decoding level roster headers from authored presence fields instead of ambiguous header scanning.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve absent level cameras instead of decoding filename text, and expose authored AI graphs, idle/death hooks, cooldown operands, elite settings, and reward tuning through content.db readers.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Scale orb drop budgets by the authored stage tuning and roll every 100-point attempt, including guaranteed drops, retaining and expiring all emitted pickups.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import authored NPC aggro modes and gate explicit alerts and added threat, preserving duplicate alerts, first-alert state, and reciprocal attacker tracking.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Align NPC idle and combat movement with authored speeds and movement buffs, and replicate combat state consistently with target acquisition and Arena mode.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Change Corruptor portals from boss-wide batch filling to individual timed spawn attempts with per-portal live counts and authored roster/cap overrides.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Gate enemy orb, catalyst, equipment, and DNA rewards by authored drop-category masks before their individual reward rolls.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Replace portal summons from a fixed ring to eight scatter attempts using a separate native LCG, authored size-class bounds, navigation and collision checks, and origin fallback.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Select Corruptor portal enemies from each phase's authored LevelConfig and the TNX-173 default using stage-eligible uniform random draws instead of inferred rank rosters and cyclic selection, including entries excluded from hordes.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Move mission 1-1 support activation from a 13-second boss admission estimate to the scripted 15-second first-clear or 2-second replay call, retaining the 6-second first-clear unlock.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Compose horde groups from authored minion and special rosters with challenge budgets, stage-dependent special ceilings, section-pool expansion, and a 15-member limit.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Compose budgeted spike groups from section rosters and authored challenge costs, replacing forced captains with mixed minion, special, and conditional agent selection.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Extend native seeded layout selection from mission 1-1 to every loaded map, sharing selected marker sets across NPCs, destructibles, obelisks, and teleporters while preserving empty alternatives.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Remove ordinary spike markers that overlap authored horde-trigger or boss exclusion volumes before campaign group planning.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import the director's consumed ServerData composition properties and load group-cost scaling from the packaged 0.2 override instead of executable fallback or fixed server constants.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Select first-time campaign enemy rosters from every party member's progress instead of only the requesting player's, falling back to normal composition when no first-time minion qualifies.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Share minion and special roster bags across campaign sections A/B/C, refilling each only after its eligible archetypes have been drawn.
- Resolve NPC profiles from authored noun and class references instead of shared stat filenames, preserving captain identities and ZelemSpecialThree_3's rank-3 awareness ranges.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import external planet and science enemy rosters and compose campaign enemies from local-only selection to authored mixed sources, including the stage-25 and stage-49 transitions.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Replace spike group sizing from a fixed 2–6 estimate to challenge-budget composition with repeat-eligible noun draws, float32 group costs, and a 15-member cap.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import authored normal and first-time enemy rosters for every map with local configuration data, replacing string-scanned pools while preserving stage limits and horde eligibility.
- Select campaign section buckets from the stage's chapter instead of always using chapter 1, while retaining full-stage enemy roster limits.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Persist HELIX's pending mission introduction in the active session so it can play after hero arrival.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Remove Haster buffs from defeated enemies and prevent delayed buff expiry from deleting a reused modifier.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Stop promoting first-clear 1-1 special-roster enemies to captains with elite stats and affixes; retain elite treatment for authored captain entries.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Fix mission 1-1's black loading screen by retaining every authored marker set during map-layout selection, including obelisks, script-only sets, and empty alternatives.

### 2026-10-01

- [#42](https://github.com/darkspinnet/darkspin/issues/42) Align 1-1 destructibles, obelisks, and ordinary enemy placement variants with the client's map seed, replacing independent layout rolls and the forced first-clear health-obelisk position.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Select 1-1's authored horde alternative, including the empty variant, remove boss prerequisites on unselected hordes, and preserve horde and boss-add choices from the run seed across restoration.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Correct mission prepare/start packets from player slots and party masks to campaign stages and map conditions, with a shared map seed preserved through rejoin and checkpoint restore.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Preserve authored creature type, drop-type choices, combat speed, planet-config references, director difficulty tuning, and marker-set conditions in campaign content; use authored combat speed for NPC movement.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import authored NPC type and noncombat movement speed for campaign enemies, using the speed for mobile idle movement while keeping preplaced dormant enemies stationary.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Replace the fixed 12-unit campaign enemy aggro boundary across all levels with each noun's authored NonPlayerClass range, including bosses and scripted adds, retaining 12 only for missing ranges.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Import authored SectionConfig buckets and use their difficulty-1 archetype counts to give first-run 1-1 sections distinct enemy rosters while retaining the provisional entrance placement.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Make first-run opening enemy selection repeatable for every chain mission, with per-level seeds and spawn-point logging for placement checks.
- [#43](https://github.com/darkspinnet/darkspin/issues/43)  Remove Vex's Time Bubble visual and affected-target modifiers when an aura is stopped by a reset or scheduling failure, using the same client cleanup as normal expiry.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Restore Vex's Time Lapse from a single-target melee hit to a nearby area attack that repeats each enemy's last 10 seconds of damage up to its Dexterity-scaled cap, with the authored hit effects.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Recheck melee reach at impact for Protonic Sword and other melee basics, preventing damage to targets that have moved out of reach and using the hero's current position for cleave selection.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Restore Missile Barrage's cast-duration bar and animation cleanup, allow cancellation throughout the cast, and stop further launches without discarding rockets already in flight.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Restore SRS-42's rocket proximity homing without a stationary prerequisite and apply the authored 3-meter explosion radius, including area-radius bonuses, instead of single-target damage.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Keep Rooted heroes at their authoritative position, stop existing pursuit, and block attack pursuit, distant trap placement, and following until the root expires while preserving attacks already in range.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Send Chrono Blink's Frozen state to enemies and projectiles so their client animations and flight pause until the freeze expires, preserving overlapping freeze durations.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Move SRS-42's Targeting Computer radar from invalid attachment slot 31 to an allocated client-supported slot, allowing movement and hero switching to remove it without stacking scans.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Preserve ranged attack animation recovery when held fire is released, preventing a following movement command from clearing the current attack's release timer.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Remove Death's Embrace's duplicate, untracked Terrified visual so its status modifier alone controls cleanup on expiry and enemy death.
- [#43](https://github.com/darkspinnet/darkspin/issues/43) Enable the client notification flag required to play HELIX's blue-obelisk access and mission-introduction voice cues; keep health obelisks and silent objective updates excluded.
-[#42](https://github.com/darkspinnet/darkspin/issues/42) Defer HELIX's mission introduction until dungeon setup commits and hero arrival finishes, instead of sending it in the first gameplay frame; log delivery for playback diagnosis.
- Run launcher self-updates first through the Patch button and Auto Patch; startup only checks availability, and an update restarts the launcher before game patching begins.
- [#41](https://github.com/darkspinnet/darkspin/issues/41) Restore authored targetable destructibles across missions 1-1 through 6-4 with matching scenery layouts and shared destruction state.
- [#42](https://github.com/darkspinnet/darkspin/issues/42) Move mission 1-1's first-clear population from synthetic formations to authored spawn candidates and roster pools, including horde and boss adds; preserve marker sections and weighted alternatives, restore its first standing repair mob and nearby elite group, and replace the speculative on-screen Haster beam-in with standing section population.
- [#37](https://github.com/darkspinnet/darkspin/issues/37) Update content verification from 2,288 to all 2,408 shipped loot definitions, including the 120 restored weapons.
- [#37](https://github.com/darkspinnet/darkspin/issues/37) Allow shipped loot definitions with empty level ranges such as 999..100 through content parsing and database storage, rebuild older content schemas, and exclude these items from generated drops and nearest-level fallback.
- [#40](https://github.com/darkspinnet/darkspin/issues/40) Expand hordes from Outer Rings onward to three independently spawned waves with a final Mutation Agent that promotes nearby enemies to elites; close authored arena gates, publish horde state through completion and reconnect, and move HELIX's Zelem reinfection cue to mission 2-3.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Give Dimensionist shields the Gravitic Stabilizer's hero status and projectile slowing behavior for every nearby player, using each shield's own radius and lifetime.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Make Frigid Caverns' Toxic Fungus attackable with its authored 5 HP and death graphics, poison-stalk explosion, and a short-lived cloud that poisons heroes on contact.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Correct Cryos geyser particle packets, repeat bursts every ten seconds, and apply damage and lingering burns even when heroes stand still.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Allow Overdrive to recharge whenever its meter is below full, double kill energy gains, and award at least four energy per kill before equipment bonuses.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Honor squad changes when continuing between missions, retain each player's selection through party voting, and initialize the new squad's own health and energy limits.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Balance Chaos Fields' planned small-enemy population across Strafing Drakon, Chrono Striker, and Blasting Fiend in equal shares while preserving spawn locations and total population.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Balance Outer Rings' planned small-enemy population across Pincering Carapace, Sting Raider, and Robo-Bomber in equal shares while preserving spawn locations and total population.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Restrict Gravitic Regulator and Gravitic Stabilizer loot to a 75% DNA chance and a separate 10% health-or-energy chance, and allow catalyst drops from totems only among destructibles.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Make Pincering Carapace use its basic bite before charging its knockback and between charge cycles, preventing long pursuits from skipping its simpler attack.
- [#37](https://github.com/darkspinnet/darkspin/issues/37) Restore 120 missing weapon definitions across Zrin, Goliath, and ten other hero families, fixing missing drops and incorrect Utility Slot metadata, and restrict hero weapon drops to their authored family instead of cross-family substitutes.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Finish enemy knockback reactions on heroes with the native landing/outro transition instead of leaving the airborne animation looping, including for multiplayer allies.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Restore Gravitic Stabilizer shield status presentation on heroes and clear it when they leave the field or the stabilizer is destroyed.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Expand Gravitic Stabilizer combat bounds from the small fallback footprint to its authored body and corners, and retain its destroyed model and collision after death and reconnect.
- [#38](https://github.com/darkspinnet/darkspin/issues/38) Slow hero projectiles inside Gravitic Stabilizer shields, including bursts, thrown shots, cloud lobs, and companion shots, while delaying impact damage and starting ground effects on arrival.

### 2026-09-30

- Let melee swings finish as misses when their target dies before impact, preserving the attack release instead of aborting the animation schedule.
- Fix enemy projectiles subtracting damage twice from client world health, preventing false hero-death cues while the server and squad HUD still show surviving health.
- Apply Decelerator's attack-speed debuff to authoritative hero attack timing and restore normal timing when the modifier is removed.
- Fix Titan's Proximity Mine walking into range without placing the mine, retain the selected ground destination, and stop movement before playing its authored placement animation.
- Make Toxicactus destructible across Verdanth by replacing scenery-only instances with damageable objects using its authored health and targetability.
- Keep PvP available from level 1 with the first Arena squad automatically unlocked.
- Retire health-drain channels before restarting enemy attacks and prevent stale channel callbacks from interrupting or restarting a newer attack.
- Restore clickable resurrection capsules with their native pickup animation and timing, including after reconnecting, and share capsule removal and revived squad health with allies.
- Fix Shade Drifter charges stopping at the hero by sending their authored destination beyond the target and preserving the charge animation and travel direction.
- Restore Botanical Tunneler's underground digging animation and moving earth effect, clearing the effect on emergence or cancellation without changing its attack timing or damage.
- Restore large and small Ancient Totems across Verdanth at their authored placements and sizes, play their destruction effect and sound, and restrict their loot to catalysts with a 75% base drop chance.
- Fix mission 3-2 Frigid Caverns hanging on a black loading screen by loading its three authored cave scenery sets before mission initialization.
- Change Ray Killer's single-target lightning shot to a seven-bolt forward fan with muzzle effects, and fix retreating from damage or nearby heroes before resuming ranged attacks, including captain variants.
- Keep Reconstruct's channel bar visible for its default three-second healing window, independent of cooldown reduction, and stop healing and effects when the button is released or movement interrupts it.
- Restore authored Gravitic Regulators and destructible Gravitic Stabilizers in Outer Ring and Chaos Fields, including stabilizer shields that slow heroes by 40% within 12.5 units and clear on exit or destruction.
- Increase Destructor rewards from one equipment item to six arranged around the fallen boss, with 60% rare and 15% epic odds per item.
- Resume idle Destructor combat automatically while a living target remains and restart Arcturus correctly after an interrupted Twin Laser.
- Hold Destructors in place during their entrance cinematics, restore Arcturus and Corruptor entrance animations, and keep entrance timing independent of the selected attack.
- Make Arachno Striker's homing projectiles track moving heroes when resolving hits so movement alone no longer prevents terror.
- Make terrified heroes automatically panic-walk around where fear began and stop when fear expires or is removed.

### 2026-09-29

- Make Swarming Herbipods engage from a shorter range and let Homing Swarm projectiles miss moving heroes and expire promptly.
- Attach SRS-42's Targeting Computer effect to the hero and remove it immediately when movement or hero switching begins.
- Require an explicit pickup interaction to consume resurrection capsules, leaving them available when no squad hero is defeated.
- Restore the hero portrait cooldown wipe after switching and keep held right-click attacks aimed at the latest cursor target without interrupting the active strike.
- Stop ordinary enemy pursuit locomotion at its collision-safe attack goal so enemies do not physically shove heroes while approaching.
- Simplify launcher bug reports to a title-only form used for the diagnostic ZIP name, with full issue details entered on GitHub.
- Let Space Barracudas teleport again after each ranged shot instead of remaining at their first blink destination.
- Remove Zrin's Pain Hounds at the end of their lifetime for every player in the mission.
- Recover hero saves containing stale client inventory rows while retaining only equipped parts the account owns.
- Restore Nightmare Vine root damage and Nocturna supernatural plants' authored spectral death presentation, and prevent their terror effect from crashing scheduled combat.
- Correct the completed and next mission names shown by the campaign reward vote.
- Restore Verdanth's destructible ancient stone totems with their destroyed model and a high catalyst drop chance.
- Keep Rezzers engaged by pursuing into Ghostly Bolt range when no resurrection target is available.
- Allow Nocturna missions with fixture-only smart-object sets to finish loading instead of disconnecting at a black screen when their scenery composition contains only deletions.
- Keep each in-mission equipment reward visually distinct in Recently Acquired while reserving its permanent inventory identity until mission completion.
- Restore Invincitron's hover-drone flight animation by driving its orbit through moving locomotion goals instead of repeated stop-position snaps.
- Select mission equipment for the deployed squad and rotate weapon rewards across its heroes before repeating one, preventing an unlocked hero's weapon family from dominating drops.

### 2026-09-28

- Restore Nocturna's destructive plants and Nightmare Vines as attackable fixtures across missions 1-3 and 1-4, including vine collapse effects, damaging live roots, dead-root transitions, and nearby enemy terror on destruction.
- Start Nashira's boss state and music with her reveal and camera focus instead of waiting for her entrance sequence to finish.
- Keep hero-switch landing knockback working in tight terrain by falling back to shorter reachable push distances.
- Make Vampiric Leapers hop toward nearby heroes and deal their landing damage instead of repeatedly jumping in place without hitting.
- Restore missing tree scenery in Nocturna mission 5-2 by composing all three authored smart-object sets.
- Stop Sync Snapshot from treating the Field Medic drone's normal client-authored orbit as a client/server position divergence.
- Restore in-mission equipment dropping by resolving temporary client identities against collected mission loot and returning the item to the ground.
- Show the generated equipment's correct visual when it is picked up by using the native recipient field and keeping transient ground loot out of the client's persistent item identity cache.
- Restore authored Nightmare Vine fixtures and their matching destructible roots throughout Nocturna, including mission 5-2.
- Restore the missing exterior roots, trees, and other authored smart-object scenery in Nocturna mission 5-1.
- Allow mission 1-4 to finish loading by including all authored Nocturna obelisk and smart-object scenery sets in campaign setup.
- Restore SRS-42's Targeting Computer scanner presentation and scanning sound when becoming stationary, and let its damage bonus build each second up to five stacks at 5% normally or 12% during Overdrive until movement resumes.
- Change Thornado's green tornado from one effect on every struck enemy to one caster-centered effect that also plays when no enemies are nearby.
- Restore HELIX's authored map introduction and portrait for every squad on campaign mission entry, plus the authored return-to-planet narration at the corresponding first-pass campaign transitions.
- Keep the mission-entry landing animation synchronized with its sound and ground shake even when zone initialization or setup preparation takes longer than usual.
- Play HELIX's authored obelisk-access line immediately after each successful blue loot-obelisk activation while keeping green health and energy obelisks silent.
- Keep catalysts locked while entering mission 1-3, then enable their drops, pickups, inventory controls, and bonuses when the scripted catalyst unlock occurs.
- Keep weapons in campaign loot rotation for heroes without a dedicated packaged weapon family by selecting the closest authored family, preferring matching class and science.
- Preserve each equipped item's identity and ownership fields in hero profile responses so weapons remain visible, retain their correct equipment slot, and submit valid inventory IDs when the hero is saved.

### 2026-09-27

- Recharge spent Overdrive from enemy kills, apply equipped and catalyst Overdrive Recharge bonuses, extend active Overdrive from kills, and preserve the meter across reconnects.
- Resume a targeted but idle enemy's action loop when directly attacked so Polaris engages instead of remaining passive.
- Restore the three starting Detail slots, preserve the four-through-six-slot upgrades, and reject hero saves that exceed the unlocked Detail limit.
- Alert an enemy and its immediately adjacent group when a ranged basic attack targets it, even when the group has not entered its normal awareness range.
- Restore Tree of Life's authored lifetime so its healing explosion and disappearance play at expiry and the ability becomes available again.
- Restore Voltroid discharge visuals by sending their authored zap as a one-shot source-to-target beam instead of a persistent attached effect.
- Save campaign squad edits when build 103 submits an all-zero placeholder for an Arena squad that does not exist yet, while retaining explicit clearing for an existing Arena squad.
- Accept build 103's namespaced inventory part identifiers when creating item details so owned equipment resolves to its stored part.
- Keep Citadel Special Two's close-range melee pursuit active instead of restarting its locomotion on every server poll.

### 2026-09-26

- Add a compact credits dialog to the Dark Spin launcher wordmark with a Darkspin website link, the project model note, and callouts
- Stop automatic Sync Snapshot capture from treating normal hero movement toward the server-issued goal as position divergence, and suppress repeat archives for an already captured object incident in the same session.
- Add a private `/taunt` reply explaining that taunt animations were introduced in a newer Darkbuild than Darkspin supports, and correct its command-help listing.
- Restore mission mouse-wheel zoom from a fixed distance to the native minimum through the mission's default distance, retaining the selected zoom while moving and switching heroes.
- Restore Sage's Enrage self-cast animation and buff metadata, use the ally-cast animation for companions, and cap regeneration at the recipient's maximum health.
- Change boss music to normal horde combat music when the boss dies by clearing the active boss flags immediately, while preserving encounter completion and Beam Out timing.
- Keep Wraith's Lifeforce Siphon channel bar active for its six-second drain window and preserve release-to-stop input, separating channel timing from cooldown reduction and the end animation.
- Populate ordinary enemies before mission exploration without arrival effects, and reserve the generic beam-in animation and spawn sound for campaign and tutorial horde waves.
- Restore continuous basic attacks while the right mouse button is held by removing a diagnostic input reset that incorrectly treated a released left mouse button as the end of the attack hold.
- Change Sage's Tree of Life from five repeated growth stages and a six-second lifetime to one full-growth effect and an eight-minute lifetime, playing its disappearance effect only at expiry and retaining the tree after a hero falls.
- Hold mission equipment pickups until successful completion, forfeiting them on abort or squad defeat and preventing reconnects or checkpoint restoration from recovering lost loot.
- Change Space Barracudas from overlapping teleport loops to one opening blink followed by ranged attacks, choosing reachable landings around the target with a preference for its rear.
- Correct enemy damage scaling from stat plus 1 to the authored stat minus 8, reducing inflated early-campaign hits while preserving hero damage.
- Preserve separate current and maximum health and energy through reconnects, checkpoint restoration, and party snapshots so recovered bars do not exceed 100% and keep flashing.
- Make sphere teleporters transfer heroes immediately once their collision footprint fits inside, and keep each gate inactive while enemies remain within roughly three Blitz collision lengths.
- Keep destroyed Gravitic Regulator bases visible and solid for the mission, including after reconnects and checkpoint restoration.
- Gate catalyst drops, pickups, and use behind campaign unlock progression and reduce obelisk catalyst drops from a 75% base chance to 5% while retaining equipment rewards.
- Move Ride the Lightning's teleport and arrival animation from immediate movement and late recovery to the authored impact time, and allow cursor-directed teleports to walkable ground without an enemy target or walking path.
- Restore mission spawning and hero switching from the short teleporter animation to the authored beam-in landing sequence, with matching effects and sound cues, consistent timing, and a brief input lock through landing.
- Save campaign squad edits when the unused Arena deck field is blank instead of rejecting the complete deck update and restoring Blitz, Sage, and Wraith.

### 2026-09-25

- Show positive fractional hits as at least 1 damage in combat text for normal and critical hits while preserving their actual health reduction.
- Remove Elite and authored affix modifiers after an enemy's death state so their hand and status effects do not remain on the corpse.
- Preserve Sync Snapshot movement incidents at detection time across capture cooldowns, retain timestamped client/server movement history, detect persistent small offsets, and distinguish the triggering object's divergence from unrelated findings.
- Show killing blows at their full resolved damage instead of the enemy's remaining health, preventing fractional-health kills from displaying a zero-damage critical hit.
- Upgrade Sync Snapshot captures with retained incidents, connection-scoped analysis, explicit client object mappings, paired trigger and aftermath keyframes, gameplay decision history, transport and worker backlog state, broader drift detection, and completeness-limited confidence.
- Add `/stat` diagnostics that compare authoritative current-hero health and power against Fang's latest client-received resource values, including object identity and deltas for spotting desyncs.
- Extend campaign loot protection across solo and multiplayer with party winner rotation, shared equipment and catalyst dry-streak relief, catalyst type and rarity rotation, and durable per-account limited-edition boss pity that cycles compatible bases.
- Apply category rotation and rarity pity to multiplayer equipment when the roll winner receives it, using that player's activated heroes for compatible weapons while retaining one party-neutral mob-drop opportunity.
- Count only unequipped owned items against inventory capacity, matching the Arsenal counter so equipped hero gear no longer prevents loot pickup.
- Give Shade Drifters the authored transparent ghostform shader already used by Ghostly Trackers, including every difficulty and captain variant.
- Let Charging Grendels pursue into headbutt range without cancelling their melee sub-action and restarting it every recovery cycle.
- Restore mission 4-3's authored Cryos geysers with staggered warning and eruption cycles, damaging heroes caught over an erupting lava crack.
- Clip Ghostly Tracker charges against their actual through-hero travel segment, preventing distant navigation geometry from cancelling or prematurely shortening the charge.
- Preserve Lightning Juggernaut death-detonation damage across its distance falloff instead of rejecting fractional falloff results at the integer damage-selection boundary.
- Compose Nocturna tree variants per placement, deduplicating Nightmare Vines with their root clusters while preserving normal trees where most authored layouts use one.
- Restore Lightning Juggernauts to their normal movement speed after completing a charge instead of leaving the temporary charge-speed state active.
- Compose mission 1-4's smart-object scenery as a deduplicated union, restoring missing roots and environmental models without overlapping repeated markers.
- Aim Phantom Charge at Arakna's cursor instead of tracking a selected enemy, damage and silence every enemy crossed, then remove its shader and release the charging pose.
- Restore Arakna's five orbiting trapped-soul slots, fill them as Soul Ravager gains kill stacks, and empty them when Phantom Burst spends those souls.
- Resolve Phantom Burst hits along each radial projectile's full path and play its authored impact effect when a projectile reaches open ground, while retaining the six-to-twelve-shot soul scaling and four-hit-per-enemy cap.
- Aim Entangling Rush at Arborus's cursor position while preserving direct-hit damage and the authored area root when enemies occupy the destination.
- Choose requested `/drop` equipment categories uniformly from squad heroes with an eligible base item, preventing valid hero weapons from being crowded out by incompatible rolls.
- Keep Voltroid Charge Friend pursuit locked to its selected ally until arrival, preventing paired Voltroids from repeatedly exchanging client locomotion positions.
- Remove Meditron's Sentry Drone during the outgoing hero's departure instead of the next hero's arrival, preventing orphaned drone visuals from accumulating across squad switches.
- Preserve committed enemy spawn packets when an optional companion attack cannot start, preventing active enemies from becoming invisible, and allow presentation-suppressed projectiles to use their authored zero release delay.
- Keep Reconstruct's looping target presentation owned by its removable attached effect instead of recreating untracked visual and audio loops on every healing tick.
- Stop Pouncing Stalkers' spent self-resurrection ring from being recreated as an untracked effect, so it disappears after defeat.
- Restore Pouncing Stalkers' health, collision, and targetability in a stable order before playing their resurrection animation, while invalidating unfinished pre-death attacks.
- Interrupt Laser Tank attacks and remove their active beams immediately when the enemy is knocked back.
- Keep mission 4-1's Obelisk and smart-object scenery on the same authored layout, removing structures from conflicting variants that have no matching navigation collision.
- Normalize restored squad resources against each hero's current maxima so an over-cap reserve hero cannot block health-capsule pickups and movement.
- Damage heroes who walk through mission 4-1's molten-metal pool, including each independently controlled multiplayer hero.
- Add solo campaign loot bags that raise equipment chances after mob dry streaks, progressively weight overdue higher rarities, and rotate successful drops through compatible categories without replacement while leaving multiplayer and developer drops unchanged.
- Restrict generated weapon loot to the selected hero's authored family, preventing heroes that share a class and genesis type from receiving each other's weapon versions.
- Deliver Cryos lava contact damage presentation packets to the moving player and nearby peers instead of losing them to a shadowed response collection.
- Present unassigned squad records as campaign squads so newly unlocked squad slots resolve correctly instead of showing `undefined` and crashing the Arsenal.
- Match Sync Snapshot client receives across the complete shared emission window while excluding capture-edge traffic and RakNet heartbeats, so aligned-clock skew no longer reports delivered payloads as missing.
- Let Voltroids attack players between ally-recharge attempts, and immediately when no eligible ally is nearby, instead of repeatedly waiting on support behavior.
- Let Sinkhole enemies finish their gravity-well recovery animation before starting another attack.
- Give developer-spawned Mutation Agents a visible level-appropriate body and their authored passive effect instead of an invisible generic melee fallback.
- Remove chance-based Mutation Agents from natural campaign populations while retaining explicit developer spawning.

### 2026-09-24

- Play Orcus's authored melee animation when his basic attack deals damage.
- Make each Protoplasm apply its growth stacks to itself so its size, health, and damage visibly increase over time.
- Detach Grappling Pulsar's pull beam from its target when the effect expires or the casting enemy dies.
- Restore mission 3-2's authored lava-crack cave layout and apply contact damage when heroes move onto an active crack.
- Apply the Dimensionist Slow Shield debuff while its targeted hero is inside the moving time bubble, including authoritative movement-speed reduction.
- Aim Zetawatt Beam damage at its authored cursor position and ignore navigation-height offsets when checking enemies along the beam.
- Accept the build-103 `/taunt` action and play its shared hero taunt animation for the local player and multiplayer allies.
- Choose mission equipment loot by available slot before selecting a compatible base item, giving weapons the same category chance as other equipment.
- Give captain Elite and authored affix modifiers a valid lifecycle start time so the client retains and displays their buffs.
- Keep empty PvP squads unavailable until the player assigns a hero, preventing the client from crashing when the second squad is selected in the Arsenal.
- Keep mission 1-1 security portals visually dormant while enemies prevent their use, including when a new encounter spawns beside a portal.
- Keep NPC positions synchronized during direct pursuit fallback so enemies remain damageable when an authored navigation route cannot be projected.
- Let melee basic attacks pursue enemies near authored navigation edges instead of repeatedly rejecting the attack when the enemy position falls outside the normal movement projection range.
- Reconcile an idle returning enemy from the player's clicked position when the client omits its target position, preventing the enemy from snapping toward a stale origin and becoming unhittable.
- Apply Orcus's disease breath and ground-slam pulses through their active attack generation so their damage, disease status, and ground-slam thorn-spike effects are no longer discarded after the cast animation.
- Restore Orcus's Consume sequence so he eats nearby summoned minions with the authored animation, removes them from the encounter, and heals for each one consumed.
- Add cross-platform `-headless` Darkspinner presentation that opens the launcher in the default browser, serves it securely from `/launcher/` on the configured game port, and hands that listener from startup progress to the shared HTTP/Blaze server without requiring a Wails window.
- Add a `-headless`-only system tray menu for reopening the browser launcher or shutting down Darkspinner cleanly.

### 2026-09-23

- Register `/drop` with Fang's chat-command transport so `/drop create` reaches the server instead of being rejected by the native client.
- Disable experimental borderless fullscreen by default, expose it only as a development-build opt-in, and initialize new client profiles in windowed mode without overwriting existing display preferences.
- Disable WebKitGTK's DMA-BUF renderer by default in Wayland sessions to prevent the Linux launcher from exiting with a display protocol error while preserving explicit environment overrides.

### 2026-09-22

- Disable Shade Drifter collision during its charge so it can complete the authored pass-through movement, then restore collision afterward.
- Reject overlapping melee basic requests instead of acknowledging hits the server did not execute, preventing false health and power feedback.
- Let Raytheoid piercing lasers continue through players to their full range instead of ending at the selected target.
- Keep Botanical Tunnelers visible to their authored burrow animation while preserving server-side intangibility and their emerge attack.
- Accept post-mission Continue requests using the active squad instead of confusing the client selection token with a squad database ID.
- Present Magnos's Kinetic Wave effect on the caster when the ability begins.
- Keep mission 2-2 scenery and enemy placements on its canonical authored smart-object layout, restoring missing trees and removing conflicting models.
- Show captains' packaged Spiky elite affix using its valid aura modifier asset.
- Replace raw and Darkaudio registry literals with packed string, resource, reference, and usage indexes, reducing the embedded registry from about 6 MiB to 1.49 MiB without compression while preserving searchable conversion metadata.
- Change Darkrun-generated audio aliases, including registry-backed names, from the `ds_` prefix to a trailing `~` so inferred filenames are immediately distinguishable from authored names.
- Show the Darkrun build version at the start of root and subcommand help output, including bare general invocation.
- Decode structurally verified XAS0 resources with their channel-interleaved frame layout, including shortened final frames, instead of misreading them as garbled XAS1 audio or preserving them as raw SNR files.
- Consolidate directly suffixed indexes, `_vN` versions, numbered variants, and numbered loop families into one normalized folder and family DSE while preserving each WAV definition and its reconstruction metadata.
- Reduce successful Darkrun conversion output to the elapsed time without repeating source and destination paths.
- Treat `darkrun convert <source> .` like an omitted destination so conversion writes the default local `.ds` directory or package.
- Give every retail WAV a pinned human-readable `~` alias without runtime lookup, remove hash identity suffixes from aliased files, and annotate DSE files with searchable audio-event, animation, package, and resource references for reconstruction.
- Trace Darkaudio events through shipped animation, noun, level, UI, effect, and pre-baked resources, pin exact names and resource-owner contexts into searchable conversion metadata, and replace ambiguous unresolved audio trees with resource-role and event-identity folders.

### 2026-09-21

- Replace Darkrun's external vgmstream dependency with native Go decoding and the Darkspin-maintained MP3 module for EA PCM16BE, XAS1, and MPEG-1/MPEG-2 EALayer3 v1 audio while continuing to encode edited WAVs as EA PCM16BE.
- Remove Draining Simian leech visuals from heroes when the draining enemy dies, even if shared effect-slot bookkeeping was cleared first.
- Anchor the Lightning Juggernaut's delayed death explosion to its rendered corpse and scale its damage from strongest nearby to weakest at the blast edge.
- Give each Space Barracuda an independent blink destination based on its own position, with a new direction on subsequent teleports.
- Aim ranged basic attacks at the cursor instead of redirecting them to a nearby enemy.
- Show Thunderstorm's cooldown on the ability HUD when its projectile storm begins.
- Initialize captain agent state before applying the Elite status and attach packaged affix modifiers to named population captains.
- Restore floating damage numbers for regular, critical, and killing hits against enemies, including co-op ally projections.
- Give converted audio streams deterministic `~` aliases derived from event, inherited parent, loop, registry, and shared-reference context; organize effects into family folders such as `effect/sfx` and `effect/scom`; annotate each WAV's DSE with searchable source keys, pointer roles, tags, and every AudioProps reference; consolidate numbered WAV derivatives with their event property list in one reconstructable DSE; and accelerate conversion with parallel WAV decoding and direct package streaming while reporting elapsed time.
- Persist each Crogenitor's creation timestamp, show it on launcher profile cards, and record the latest successful remote connection date beside its server address.
- Record the last local launch for each Crogenitor and show profile level and last-played date in local, Detached, and Remote selectors.
- Cache remote Crogenitor and server metadata locally, refresh servers in the background every two days, and refresh profile progress when a launched remote game exits.
- Move Botanical Tunnelers toward their target with the underground dirt-trail animation active, then emerge with their poison attack and wait through the authored cooldown before burrowing again.
- Restore Goliath's Shockwave to its full authored 4-metre reach and 6-metre hit arc, and let Zetawatt Beam pierce every enemy along its 35-metre path regardless of aggro target.
- Use Nightmare Vines' authored dead graphics state, retain their destroyed tree remnants, and avoid overlaying generic creature-death and Zelem explosion effects.
- Tag locally built Darkspinner versions with the current seven-character Git commit, such as `1.0.4-dev-db3367e`, while preserving stable and unstable release versioning.
- Change the launcher readiness message from `DarkSpinner ready` to `DarkSpinner is ready`.
- Limit Remote, Detached, LAN multiplayer, and server-port controls to development and unstable Darkspinner builds while keeping production focused on Launch and Config.
- Match the Detached Crogenitor selector spacing and card inset to the Launch and Remote selectors.
- Give Remote a blue tab, portrait, profile-label, and Play accent and Detached a matching purple accent while retaining green for Launch.
- Reformat launcher profile details, including the remote server address, into aligned property and regular-weight value rows with dividers between fields, concise numeric Crogenitor levels, and level badges on selected portraits.
- Add `/drop` command help and `/drop create [weapon|hand|foot|offense|defense|utility]` to generate a collectible campaign item from the current map, difficulty, nearby enemy context, active squad, and optional equipment category while reporting every drop roll in chat.
- Give every campaign run a unique persisted loot seed, derive mission streams from the map and difficulty, and restore the exact drop random state when continuing from a checkpoint.
- Replace the launcher's custom UI with shadcn-vue in dark mode with an emerald green accent, deep green action buttons, centered underline navigation, a wider launch panel, grouped profile controls, profile information cards, compact headerless configuration cards, keyboard-accessible menus, and themed dialogs.
- Replace the Field Manual placeholder with current campaign controls, mission flow, party setup, prominent bug reporting, recovery commands, and a separate developer-tools reference.
- Encode Campaign leaderboard progression with separate threat and star ranks so levels display correctly instead of values such as `0-4★3`.
- Round profile and Campaign leaderboard Kill/Death Ratio values to two decimal places.
- Give boss equipment drops a rare chance to use the Hyperspatial Protector, Galactic Eviscerator, or Darkmatter Starhelm base with mission-scaled levels, rarity, and affixes.
- Restore Quantum Blink's authored slide animation, five randomized strike poses, one-second ending pose, and final animation reset.
- Keep each co-op campaign member active after another player enters or aborts from victory results, allowing every ally to finish their own Beam Out instead of becoming stranded on a black screen.
- Send `/victory` boss completion to every connected co-op ally so each player can enter the shared victory and Beam Out result flow.
- Exclude full inventories before multiplayer equipment rolls, reroll if the selected inventory fills before grant, and play the pickup emote on the winning hero after a successful award.

### 2026-09-20

- Share collected DNA, health capsules, and power capsules across every connected co-op ally, including persistent DNA balances and synchronized active and reserve hero resources.
- Replace zero-value capsule pickup notices with the party's actual restored amount, and leave unneeded power capsules available after the Power full error.
- Remove Terrified gameplay state and modifier effects from defeated enemies across every co-op session while preserving the remaining duration on living splash targets.
- Move AI-controlled co-op allies and their summons through a teleporter when a human ally uses it so assistance resumes on the destination side.
- Reject campaign equipment pickups before their animation when inventory is full, keep the item available, and report the current capacity in game chat.
- Encode absent item prefixes and suffixes as null assets so pickup cards, Editor inventory, and subsequent mission loading do not resolve a bogus empty-string asset.
- Mark Remote play and the multiplayer-connections setting as still under development in the launcher.
- Extend Dendrone co-op spawn initialization to Healing Sprite, Beast Sentinel, Fire Tempest, Sentry Drone, and Plasma Sentinel summons, and send Sentry Drone's dungeon-entry spawn to allies.
- Replicate companion follow and attack starts, Dendrone respawns, movement-canceled channel effects, orb pickup presentation, and timed-area or Shockwave failure cleanup to co-op allies.
- Change map bosses from the ordinary equipment-drop chance to one guaranteed equipment drop per kill.
- Resume charging enemies after interrupted cooldown waits instead of leaving their attack action stalled.
- Correct Shade Drifter charge damage from projectile classification to its authored IgnorePlayerCount descriptor.
- Add co-op Omicron and Gravitic Confiner encounters with a shared one-or-two-per-map budget, channeled cage damage, ally-rescue controls, and cleanup when the captor is disabled or no rescuer remains.
- Remove Tree of Life from every connected co-op client if a healing tick fails, rather than leaving its animation running after the server stops the effect.
- Remove an aborting co-op player's party slot, heroes, and summons from teammates' clients while preserving the remaining party's mission, including when the host leaves.
- Keep ranged /ai firing between evasive moves instead of repeatedly extending dodges, and stop special-ability cooldowns from delaying basic attacks.
- Initialize Dendrones with their actual owner's player slot, explicit position, and stopped movement on co-op spawn and rejoin.
- Fix Tree of Life stopping on the second co-op player's healing tick, heal nearby allied squads and companions, and synchronize their health using the correct owning player.
- Let ranged heroes in /ai sidestep approaching projectiles and reposition between attacks while respecting movement restrictions and attack cooldowns.
- Replay teammates' current loading status when rejoining co-op so an already-ready ally does not remain at 0% in the reconnecting client.
- Keep unlocked teleporters usable by every co-op member after allies cross or backtrack, and synchronize pad activation and teleport presentation across clients.
- Add /ai for multiplayer co-op and PvP to assist allies with basic attacks, occasional abilities, and nearby following; movement, /follow, or another /ai returns control to the player.
- Preserve Continue and the shared co-op mission when a defeated player returns to ship or exits while an ally's squad is still alive, including when the departing player is the host.
- Change /recap from restoring only the caller's reserves to resurrecting fallen heroes across the connected co-op party, restoring control and synchronizing revived allies on every client.
- Send equipment pickup interaction data to teammates so dropped items respond to clicks on every client.
- Reannounce teammate player slots when rejoining co-op so their hero health bars have valid owning-player records in the new client.
- Drive the following player's own hero through reliable locomotion updates because ordinary movement replication is ignored for locally controlled heroes.
- Reload mission resources before sending a retained co-op rejoin snapshot on Continue, and restore defeated heroes with their death pose instead of a living beam-in.
- Deliver the final hero's death presentation to teammates after a party wipe instead of leaving that hero visibly alive, and flush queued removals before mission failure.
- Wait until every connected party member's entire squad is defeated before showing mission failure, keeping surviving allies and enemies active after an individual squad wipe.
- Remove Sage's Dendrones from every teammate's view when he dies, including deaths caused by NPCs simulated through another party member.
- Remove collected DNA pickups from teammates' views and show the collector's pickup effect when an ally gathers them.
- Send Ride the Lightning's authored start animation to teammates along with its teleport so allies can see the cast.
- Refresh ally-follow movement between input commands, maintain a three-unit gap, and send the navigation-resolved destination to the following client and teammates.
- Forward /follow through Fang to the server's ally-follow command instead of rejecting it as unrecognized.
- Replicate attack pursuit movement to teammates immediately when a hero starts approaching an out-of-range enemy.
- Synchronize deployed heroes' rendered positions with the server's placement after local and teammate creation, including mission entry and reconnect rosters.
- Show Continue and Start Fresh for live campaign sessions as well as saved checkpoints, reattach live membership after login, and preserve other party members when starting fresh.
- Send every campaign party member's identity and squad before completing the multiplayer roster merge, preserving each client's loading status.

### 2026-09-19

- Restore missing Nightmare Vines as destructible fixtures at their authored positions and scales, preserving the roots beneath them from the same Nocturna map variant.
- Publish hero combat-state transitions so the client's authored victory-idle animations can play after fights, while preserving stealth state.
- Keep Healing Sprite healing ticks running when it follows its hero by accepting follow updates without scheduled-arrival metadata.
- Clear Pterodyne's movement goal after its scream before returning animation control to idle during cooldown.

### 2026-09-18

- Preserve removed campaign squad members across relaunches by leaving saved empty slots empty during login repair.
- Stop automatically duplicating campaign heroes into PvP squads, repair overlapping PvP assignments on login, and save explicitly emptied squads so removed heroes remain available in the Arsenal.
- Include Arsenal slot model IDs, suppression state and pending model resources in snapshots to diagnose invisible heroes with an intact catalogue.
- Avoid server startup timeouts by loading ability coefficients once instead of repeatedly scanning the content cache for each token.
- Correct the Arsenal snapshot controller address and capture catalogue counts even when the collection UI cannot be read.
- Capture Arsenal collection counts, filters and scroll position in manual snapshots even while the gameplay clock is inactive.
- Use available saved appearance revisions in Arsenal account, deck and hero responses so legacy saves do not request nonexistent image revisions; use noun templates when the saved appearance is missing.
- Synchronize enemy pull and knockback endpoints with the client physics mover, cancel stale melee pursuit, and refresh current health and power after the forced reaction.
- Play a death animation for killed Dendrones before removing their corpses, while preserving their existing respawn delay.
- Keep editor image filenames, saved hero revisions and save responses synchronized, reserve revisions across accounts to prevent appearance overwrites, and log rejected saves.
- Restore Wraith's Pummel impact event when recovering its melee definition so accepted hits include the authored visual and sound effects.
- Create a safe mission checkpoint after deployment so Continue is available before the first defeated enemy group or pickup, including newly initialized co-op members.
- Seed players joining an already-populated co-op zone with existing NPC positions, facing, resources and targets, instead of sending only later updates for enemies they never received.
- Honor party leave requests followed by trailing shutdown RPCs, remove disconnected heroes and companions from teammates' scenes immediately, and restore them on successful reconnect.
- Hold co-op NPC spawns and world updates until each player's dungeon scene is ready, and preserve queued packets across loading transitions so enemies cannot attack a client that missed their spawn.
- Send co-op teammates the same beam-in position, effect and animation after hero creation, and keep missing player entry markers near the current map's entrance.
- Preserve teammate readiness during hero roster refreshes instead of resetting already-entered players to loading and causing misleading cinematic wait messages.
- Deliver delayed NPC movement, attacks and effects to every campaign teammate, preserve spawn-before-movement ordering, and use the actual shared pursuit target instead of reconstructing it per player.
- Add an Open Bug Folder link at the top left of the report dialog, available before creating a report.
- Resolve multiplayer hero appearances from available saved image versions instead of stat revisions, falling back to the hero's shipped template when the saved appearance is missing.
- Remove a quitting player from the multiplayer party when their leave request is followed by disconnect, and notify teammates of the removal and any leader change.
- Synchronize enemy target and combat state with teammates, and deliver pursuit arrivals and Arc Welding Melee attack continuations to every player in the zone.
- Show catalyst pickup poses and animations to teammates, and synchronize player-indexed catalyst inventories and link bonuses after pickups, moves and drops.

### 2026-09-17

- Infer Darkrun conversion destinations from package names: Creatures.package extracts to Creatures.ds, and Creatures.ds repacks to Creatures.package.
- Link to the vgmstream GitHub releases page when Darkrun audio conversion cannot find vgmstream-cli.
- Preserve each companion attack's damage classification and position, carry Sprout's poison element into resistance checks, and stop applying area mitigation to Expunge's single-target remaining-damage burst.
- Fix multiplayer Thorn Bark reflection and attribute its damage, rewards and feedback to the struck hero; prevent life-drain healing after a damage reaction kills the enemy.
- Honor the struck hero's debuff immunity for multiplayer enemy poison, vulnerabilities and control effects, and apply only the strongest overlapping Crushing Dread aura to campaign damage.
- Apply catalyst primary-stat bonuses to damage and healing, propagate elemental damage and defense-based attack bonuses through inventory changes, and respect shield direction for Thorn Bark reflection.
- Preserve pet and burn damage classifications and combined area/periodic defenses, apply companions' own defense ratings, honor finite TC shields in duels, and keep scripted deaths independent of combat resistance.
- Apply enemy physical and energy defense ratings with difficulty scaling, cap ordinary stacked mitigation at 50% and temporary damage reduction at 75%, and preserve scripted immunity phases.
- Apply Soul Link damage before selecting a replacement hero, prevent hit reactions on replacements, enable defensive hit stacks in duels, and include ally auras in companions' mitigation cap.
- Fix shifted equipment suffix stats that incorrectly granted extreme damage reduction and misapplied physical and energy modifiers; refresh the server content cache automatically.
- Fix Shadow Doppler effects, The Corruptor's combat behavior, and Enemy Portal visuals; rebalance stacked defenses to prevent immunity.
- Improve windowed and borderless modes, resolution changes, saved settings, and HUD resizing; restore Enter-to-chat.
- Fix tutorial loading, XP display, Return to Ship, and squad unlocks; default new Crogenitors to skipping the tutorial while keeping it available.
- Improve launcher bug reporting, icons, version display, and update progress; disable cinematic skipping.
- Expand releases to more Windows, macOS, and Linux architectures, add standalone Darkrun downloads, and simplify unstable build labels.
- Strengthen security with dependency updates, safer content parsing, authentication hardening, and private vulnerability reporting.

### 2026-09-16

- Prepare the darkspinnet public launch with permanent download links, stable release ZIPs, and unstable builds with Windows self-updates.
- Fix duel lobbies stalling before squad selection.

### 2026-09-07

- Change Invincitron's hover drone from remaining at its owner's position to circling above him, with its firing position following the same orbit.
- Restore Nashira's Shadow Panic shriek on her melee/lob attack paths, with timed nearby fear, a fifteen-second cooldown, and normal attacks resuming after the cast.
- Change Nashira illusion deaths from the full boss death animation to a brief duplication-effect disappearance; preserve the real boss's death sequence.
- Fix boss-summoned Exploder Scarabs failing damage and explosion processing because they were incorrectly treated as boss-wave actors.
- Change Laser Tank beams from following heroes to fixed placement anchors, with explicit effect cleanup when firing ends or is interrupted.
