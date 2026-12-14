---PR 258 baseline. One native click, no retries or movement inputs during observation.
local must, check = scenario.Must, scenario.Check

local function distance(a, b)
    return math.sqrt((a.x-b.x)^2 + (a.y-b.y)^2 + (a.z-b.z)^2)
end

local function stage(client, origin, extra)
    local cursor = must(client.Chat:Snapshot()).cursor
    must(client.Chat:SendCommand("/drop create weapon"))
    local reply = must(client.Chat:Wait(cursor, "/drop", 5000))
    assert(reply.reply:find("Campaign equipment drop debug queued", 1, true), reply.reply)
    -- Allow the registered equipment to finish its native drop flight.
    check(scenario.Sleep(2000))
    local world = must(client.World:SnapshotLiving())
    assert(world.is_pickup_available and world.equipment_drop_count == 1 and world.equipment_drop_id > 0,
        "expected one equipment registration")
    local target, reach = world.equipment_drop_position, world.hero.pickup_range
    assert(reach > 0, "pickup range unavailable")
    for i = 0, 15 do
        local angle = i * math.pi / 8
        local point = {x=target.x + (reach+extra)*math.cos(angle), y=target.y + (reach+extra)*math.sin(angle), z=target.z}
        local path, err = client.World:Path(target, point)
        if not err and path.is_available and path.is_complete and not path.is_truncated then
            local p = path.goal.position
            if distance(p, origin) > reach+1 and distance(p, target) > reach+3 then
                must(client.World:PlaceHero(p))
                check(scenario.Sleep(1000))
                local native = must(client.World:SnapshotNative()).gameplay_state
                assert(native.is_available and distance(native.position, p) < 1, "native placement failed")
                return world.equipment_drop_id, target, reach
            end
        end
    end
    error("no out-of-range fixture position")
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="pickup", is_admin=true,
        hero_nouns={1667741389,3618328019,749013658}, chain_progression=1}))
    local client = must(profile:Launch({client_id="pickup", launch_mode="normal",
        screen_width=1280, screen_height=720, native_ui_scale_percent=100,
        is_intro_skipped=true, is_cinematic_skipped=true}))
    check(client:SetTimeout(90000))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=258, is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    local initial = must(client.World:Ready())
    local origin = initial.hero.position
    for trial, extra in ipairs({4,6,8,10,4,6,8,10,4,6,8,10}) do
        if trial > 1 then
            must(client.World:PlaceHero(origin))
            check(scenario.Sleep(1000))
        end
        local parts = must(client.World:SnapshotLiving()).mission_equipment_count
        local id, target, reach = stage(client, origin, extra)
        local hero = must(client.World:SnapshotLiving()).hero
        local position = must(client.World:SnapshotNative()).gameplay_state.position
        assert(distance(position, target) > reach, "pickup already in range")
        check(scenario.Log(string.format("PICKUP trial=%d id=%d range=%.2f distance=%.2f parts=%d revision=%d",
            trial, id, reach, distance(position,target), parts, hero.motion_revision)))
        local start = scenario.Time()
        local click = must(client.World:Click({x=target.x,y=target.y,z=target.z+0.5}))
        assert(click.is_processed and click.gameplay_click and click.gameplay_click.is_press_poll_observed
            and click.gameplay_click.is_release_poll_observed, "native click incomplete")
        check(scenario.Log("PICKUP handle=" .. tostring(click.gameplay_click.retained_handle)))
        local sawPursuit, world = false, nil
        repeat
            world = must(client.World:SnapshotLiving())
            hero = world.hero
            assert(world.zone_generation == initial.zone_generation and hero.object_id == initial.hero.object_id
                and world.is_pickup_available and hero.is_movement_available, "invalid observation")
            local native = must(client.World:SnapshotNative()).gameplay_state
            assert(native.is_available and native.is_world_active and native.position, "native state unavailable")
            sawPursuit = sawPursuit or hero.pickup_target_id == id
            check(scenario.Log(string.format("PICKUP ms=%d pending=%d revision=%d slow=%.2f speed=%.2f server=%.2f native=%.2f drop=%d",
                scenario.Time()-start, hero.pickup_target_id, hero.motion_revision, hero.hostile_movement_modifier, hero.movement_speed,
                distance(hero.movement_position,target), distance(native.position,target), world.equipment_drop_id)))
            check(scenario.Sleep(scenario.Time()-start < 1500 and 40 or 250))
        until scenario.Time()-start >= 9500 or world.mission_equipment_count > parts
        local after = world.mission_equipment_count
        check(scenario.Log("PICKUP pursuit_observed=" .. tostring(sawPursuit) .. " parts_after=" .. after))
        if not sawPursuit or after ~= parts+1 then must(client.Diagnostics:Capture("pickup-outcome")) end
        assert(sawPursuit, "INCONCLUSIVE no matching pursuit sampled; inspect server transfer log")
        assert(world.equipment_drop_count == 0 and after == parts+1, "pickup did not commit after one click")
        check(scenario.Log("PASS out-of-range pickup committed once"))
    end
end
