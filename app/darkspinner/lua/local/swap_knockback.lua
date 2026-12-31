local must, check = scenario.Must, scenario.Check

local function observe(client, ids, start, label)
    local world = must(client.World:Snapshot())
    local hero = assert(world.hero)
    local line = string.format("%s t=%d slot=%d hp=%.1f pos=%.2f,%.2f", label,
        scenario.Time() - start, hero.index, hero.hit_point, hero.position.x, hero.position.y)
    local close = 0
    for _, npc in ipairs(world.npcs) do
        if ids[npc.object_id] and not npc.is_dead and npc.is_published then
            local distance = math.sqrt(npc.distance_squared)
            if distance <= 3 then close = close + 1 end
            line = line .. string.format(" npc=%d d=%.2f pos=%.2f,%.2f", npc.object_id,
                distance, npc.position.x, npc.position.y)
        end
    end
    check(scenario.Log(line))
    return close, hero.index
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({
        name = "knockback", hero_nouns = {1667741389, 3618328019, 749013658}, chain_progression = 1,
    }))
    local client = must(profile:Launch({client_id = "knockback", launch_mode = "normal",
        screen_width = 1280, screen_height = 720, native_ui_scale_percent = 100}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed = 104729, is_ambient_population_suppressed = true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    check(scenario.Sleep(2000))
    local ids, actors = {}, {}
    local origin = must(client.World:Snapshot()).hero.position
    for i, offset in ipairs({{2.5, 0}, {-1, 2.3}, {-1, -2.3}}) do
        local actor = must(client.World:SpawnControlledNPC("NoctBasicMeleeDog.Noun"))
        actors[i] = actor
        ids[actor.ObjectID] = true
        must(actor:Move({x = origin.x + offset[1], y = origin.y + offset[2], z = origin.z}))
    end
    check(scenario.Log("Capture ready. The minions will engage in 20 seconds."))
    check(scenario.Sleep(20000))
    for _, actor in ipairs(actors) do must(actor:SetAI(true)) end
    local start = scenario.Time()
    local close = 0
    repeat
        check(scenario.Sleep(150))
        close = observe(client, ids, start, "approach")
    until close >= 2 or scenario.Time() - start >= 12000
    local frame = must(client.UI:Screenshot("before"))
    if close < 2 then
        must(client.Diagnostics:Capture("approach"))
        return "Insufficient living minions within three meters"
    end
    start = scenario.Time()
    must(client.UI:Click(math.floor(frame.width * 0.779), 674))
    local slot = 0
    for i = 1, 42 do
        local label = string.format("swap-%02d", i)
        close, slot = observe(client, ids, start, label)
        must(client.UI:Screenshot(label))
        if scenario.Time() - start >= 4200 then break end
        check(scenario.Sleep(65))
    end
    must(client.Diagnostics:Capture("swap-recovery"))
    if slot ~= 1 then return "Second hero did not deploy" end
    return nil
end
