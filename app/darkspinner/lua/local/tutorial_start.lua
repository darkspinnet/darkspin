---Capture the first tutorial and its return to the ship on an unseeded Crogenitor.
local must, check = scenario.Must, scenario.Check

local function capture(client, label)
    local report, failure = client.Diagnostics:Capture(label)
    if report ~= nil then
        check(scenario.Log(label .. " manifest=" .. tostring(report.manifest_path)))
    end
    if failure ~= nil then
        check(scenario.Log(label .. " capture incomplete: " .. tostring(failure)))
    end
end

local function watchShipReturn(client, previousPresenceRevision)
    local deadline = scenario.Time() + 60000
    local blackSince, nonblackSince, isEscapeSent = nil, nil, false
    local frame = 0
    repeat
        local profile = must(client.Scene:Snapshot())
        local cinematic = must(client.Cinematic:Snapshot())
        frame = frame + 1
        local screenshot = must(client.UI:Screenshot("tutorial-return-frame-" .. frame))
        local pixels = screenshot.pixels
        local now = scenario.Time()
        if pixels ~= nil and pixels.is_available then
            if pixels.near_black_fraction >= 0.995 then
                blackSince = blackSince or now
                nonblackSince = nil
            else
                blackSince = nil
                nonblackSince = nonblackSince or now
            end
        else
            blackSince, nonblackSince = nil, nil
        end
        local room = profile.presence.location
        if profile.game_id == 0 and profile.is_authenticated and (room == scene.Arsenal or room == scene.Navigation)
            and nonblackSince ~= nil and now - nonblackSince >= 4000
            and cinematic.is_available and not cinematic.is_active
            and not cinematic.is_transitioning and not cinematic.is_movie_playing then
            must(client.Scene:Wait(room, 5000, previousPresenceRevision))
            capture(client, "tutorial-return-to-ship")
            return
        end
        if blackSince ~= nil and now - blackSince >= 10000 then
            if not isEscapeSent then
                capture(client, "tutorial-return-sustained-black")
            end
            if not isEscapeSent and cinematic.is_available and cinematic.is_active and cinematic.is_skippable then
                check(scenario.Log("Sending one Escape after 10 seconds of black frames in a skippable cinematic"))
                must(client.UI:Press("Escape"))
                isEscapeSent = true
                blackSince = nil
            else
                error("return to ship stayed black for at least 10 seconds")
            end
        end
        check(scenario.Sleep(2000))
    until scenario.Time() >= deadline
    error("tutorial did not leave the game and reach a visible ship room")
end

local function exerciseTutorial(client)
    must(client:Login())
    capture(client, "tutorial-before-entry")

    -- The fixed-size fresh client shows Start at this point in onboarding.
    -- If Escape opened Options at the end of the intro, the same point
    -- selects Resume Game. Recheck the ship state before a second click.
    local deadline = scenario.Time() + 75000
    local escapes, attempts = 0, 0
    local nextActionAt = scenario.Time()
    repeat
        local profile = must(client.Scene:Snapshot())
        if profile.game_id ~= 0 then
            check(scenario.Log("Tutorial Start created game " .. profile.game_id))
            break
        end
        local cinematic, probeError = client.Cinematic:Snapshot()
        if probeError == nil and cinematic ~= nil and cinematic.is_available then
            if escapes < 3 and scenario.Time() >= nextActionAt
                and cinematic.is_active and cinematic.is_skippable and not cinematic.is_transitioning then
                escapes = escapes + 1
                must(client.UI:Screenshot("tutorial-intro-before-escape-" .. escapes))
                must(client.UI:Press("Escape"))
                nextActionAt = scenario.Time() + 5000
            elseif attempts < 2 and scenario.Time() >= nextActionAt and cinematic.game_mode == 0
                and cinematic.mode == 2 and cinematic.next_mode == 2 and cinematic.current_room == 2
                and not cinematic.is_active and not cinematic.is_transitioning and not cinematic.is_movie_playing then
                attempts = attempts + 1
                must(client.UI:Screenshot("tutorial-start-prompt-" .. attempts))
                must(client.UI:Click(625, 285))
                nextActionAt = scenario.Time() + 3500
            end
        end
        if scenario.Time() >= deadline then error("no tutorial game was created after login") end
        check(scenario.Sleep(500))
    until false

    capture(client, "tutorial-after-start")
    must(client.World:Ready(20000))
    capture(client, "tutorial-world-ready")

    -- Keep the entry reproduction separate from the optional completion path.
    local chat = must(client.Chat:Snapshot())
    must(client.UI:Press("Enter"))
    check(scenario.Sleep(250))
    local typed = must(client.UI:Type("/victory"))
    if typed.processed_character_count ~= #"/victory" then
        error("tutorial victory command was not completely typed")
    end
    must(client.UI:Press("Enter"))
    local reply = must(client.Chat:Wait(chat.cursor, "/victory", 10000))
    if reply.reply ~= "Completing the active level with victory" then
        error("tutorial victory command: " .. reply.reply)
    end
    local victoryDeadline = scenario.Time() + 10000
    repeat
        local world = must(client.World:Snapshot())
        if world.boss ~= nil and world.boss.is_complete and world.boss.leader_object_id ~= 0 then
            break
        end
        if scenario.Time() >= victoryDeadline then
            error("tutorial victory did not publish boss completion")
        end
        check(scenario.Sleep(250))
    until false
    capture(client, "tutorial-before-return")
    local profile = must(client.Scene:Snapshot())
    must(client.Mission:BeamOut(40000))
    watchShipReturn(client, profile.presence.revision)
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name = "tutorial-start", is_tutorial_fresh = true}))
    local client = must(profile:Launch({
        client_id = "tutorial-start", launch_mode = "normal", timeout_ms = 90000,
        screen_width = 1280, screen_height = 720,
        is_intro_skipped = false, is_cinematic_skipped = false,
    }))
    local ok, failure = pcall(exerciseTutorial, client)
    if not ok then
        capture(client, "tutorial-start-failure")
        error(failure)
    end
end
