---Enable DB's Palace in Config → Addons. Leaves the isolated client in the Palace for manual play.
local must, check = scenario.Must, scenario.Check

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({
        name = "Palace", is_admin = true, chain_progression = 1,
        hero_nouns = {1667741389, 3618328019, 749013658},
    }))
    local client = must(profile:Launch({client_id = "palace", launch_mode = "normal",
        is_intro_skipped = true, is_cinematic_skipped = true,
        screen_width = 1280, screen_height = 720, native_ui_scale_percent = 100}))
    check(client:SetTimeout(90000))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))

    local cursor = must(client.Chat:Snapshot()).cursor
    -- The scenario server's direct send uses a tell. Submit through ship chat.
    local command = "/warp tnx173_3_127"
    if not must(client.UI:Press("Enter")).is_processed then error("Chat did not open") end
    check(scenario.Sleep(250))
    local typed = must(client.UI:Type(command))
    if typed.processed_character_count ~= #command then error("Incomplete warp command") end
    if not must(client.UI:Press("Enter")).is_processed then error("Warp was not submitted") end
    local response = must(client.Chat:Wait(cursor, "/warp", 30000))
    if response.source ~= "server_command_reply" or not string.find(response.reply, "Next campaign mission will warp to tnx173_3", 1, true) then
        error("Enable DB's Palace in Config → Addons before starting this scenario. " .. response.reply)
    end
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    local mission = must(profile:Snapshot()).mission
    if mission.asset ~= "tnx173_3" then error("Unexpected destination: " .. tostring(mission.asset)) end
    check(scenario.Sleep(2500))
    must(client.UI:Screenshot("palace-ready"))
    check(scenario.Log("DB's Palace ready for manual play. Stop the session from the Lua page when finished."))
end
