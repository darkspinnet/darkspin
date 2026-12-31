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
        name = "hovercheck", hero_nouns = {1667741389, 3618328019, 749013658}, chain_progression = 1,
    }))
    local client = must(profile:Launch({client_id = "hovercheck", launch_mode = "normal",
        screen_width = 1280, screen_height = 720, native_ui_scale_percent = 100}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed = 104729, is_ambient_population_suppressed = true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    check(scenario.Sleep(2000))
    must(client.UI:Screenshot("ready"))
    check(scenario.Sleep(1900))
    must(client.UI:Screenshot("bench"))
    must(client.UI:Click(995,674))
    check(scenario.Sleep(3900))
    must(client.UI:Screenshot("after"))
    for _,label in ipairs({"return","third","health","power","skill","party","back"}) do
        check(scenario.Sleep(1800))
        must(client.UI:Screenshot(label))
    end
    return nil
end
