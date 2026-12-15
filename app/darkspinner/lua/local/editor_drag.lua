local must, check = scenario.Must, scenario.Check

local function capture(client, label)
    check(scenario.Sleep(1100))
    must(client.UI:Screenshot(label))
end

local function drag(client, label, x, y)
    must(client.UI:Drag(x, y, 640, 318))
    capture(client, label)
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({
        name = "editor-drag", is_admin = true, chain_progression = 7,
        hero_nouns = {1667741389, 3618328019, 3524487169}
    }))
    local client = must(profile:Launch({client_id="editor-drag", launch_mode="normal",
        screen_width=1280, screen_height=720, native_ui_scale_percent=100}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    for _, id in ipairs({823, 820, 821, 823, 820, 821}) do
        local cursor = must(client.Chat:Snapshot()).cursor
        must(client.Chat:SendCommand("/summon " .. id .. " 0 0 0"))
        local reply = must(client.Chat:Wait(cursor, "/summon", 5000))
        assert(reply.reply:find("Summoned rigblock", 1, true), reply.reply)
    end
    capture(client, "arsenal")
    must(client.Scene:Set(scene.Editor))
    check(scenario.Sleep(2000))
    must(client.UI:Hierarchy())
    must(client.UI:Click(196, 122))
    capture(client, "before")
    drag(client, "first", 55, 210)
    drag(client, "replacement", 137, 210)
    drag(client, "retry", 55, 210)
    must(client.UI:Click(1202, 627))
    capture(client, "heroes")
    must(client.UI:Click(676, 590))
    check(scenario.Sleep(600))
    must(client.UI:Click(676, 611))
    check(scenario.Sleep(2000))
    capture(client, "switch")
    drag(client, "second-hero", 55, 210)
    must(client.Diagnostics:Capture("editor-drag"))
end
