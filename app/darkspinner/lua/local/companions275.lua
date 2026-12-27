---Issue 275. Compare Char's paid summon and two enrages, then observe idle Meditron lasers.
local must, check = scenario.Must, scenario.Check
local function wait(ms) check(scenario.Sleep(ms)) end
local function log(text) check(scenario.Log("275 " .. text)) end

local function cast(client, label)
    must(client.World:RestoreHero())
    must(client.World:ResetCooldowns())
    wait(900)
    local before = must(client.World:SnapshotLiving())
    local revision = before.ability.last_dispatch and before.ability.last_dispatch.revision or 0
    local p = before.hero.position
    assert(before.hero.noun == 709733043, "Char Delta missing")
    assert(must(client.UI:Click(575,655)).is_processed, "hotbar input failed")
    wait(300)
    assert(must(client.World:Click({x=p.x+3,y=p.y,z=p.z})).is_processed, "aim failed")
    local deadline = scenario.Time()+6000
    repeat
        wait(100)
        local world = must(client.World:SnapshotLiving())
        local d = world.ability.last_dispatch
        local cost = before.hero.mana_point - world.hero.mana_point
        if d and d.revision > revision then
            assert(d.actor_object_id == before.hero.object_id and d.ability_id == 2087191227
                and d.slot == "special_two" and d.revision == revision+1, "unexpected dispatch")
            if cost > 0 then
                log(label .. " revision=" .. d.revision .. " energy=" .. cost)
                return cost
            end
        end
    until scenario.Time() >= deadline
    error(label .. " missing paid cast")
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="companions275",
        hero_nouns={709733043,185979955,749013658},chain_progression=1}))
    local client = must(profile:Launch({client_id="companions275",launch_mode="normal",
        screen_width=1280,screen_height=720,native_ui_scale_percent=100,timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    must(client.World:Ready())
    wait(3000)
    local summon = cast(client,"summon")
    wait(3000)
    local first = cast(client,"enrage")
    wait(16500)
    local second = cast(client,"repeat")
    assert(math.abs(first-summon/2)<2 and math.abs(second-summon/2)<2, "enrage costs differ from half summon")
    log("repeat enrage payment passed")
    wait(2500)
    must(client.World:SelectHero(1))
    wait(4000)
    local world = must(client.World:SnapshotLiving())
    assert(world.hero.noun == 185979955, "Meditron Beta missing")
    local npc = must(client.World:SpawnControlledNPC("CitadelBasicGunner.Noun"))
    local initial = must(npc:Snapshot())
    local p = initial.position
    log("idle target hp=" .. initial.hit_point .. " dx=" .. (p.x-world.hero.position.x) .. " dy=" .. (p.y-world.hero.position.y))
    local deadline, hp, drops = scenario.Time()+15000, initial.hit_point, 0
    repeat
        wait(100)
        local target = must(npc:Snapshot())
        local current = must(client.World:SnapshotLiving())
        assert(not target.is_ai_enabled and current.hero.object_id == world.hero.object_id, "fixture changed")
        if target.hit_point < hp then
            drops = drops+1
            hp = target.hit_point
            log("idle hit=" .. drops .. " hp=" .. hp)
            if drops >= 2 then return end
        end
    until scenario.Time() >= deadline
    error("missing repeated idle drone damage")
end
