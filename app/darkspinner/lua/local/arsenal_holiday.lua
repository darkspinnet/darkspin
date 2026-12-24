local must, check = scenario.Must, scenario.Check

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({
        name = "arsenal-holiday", chain_progression = 1,
        hero_nouns = {1667741389, 3618328019, 749013658}
    }))
    local client = must(profile:Launch({
        client_id = "arsenal-holiday", launch_mode = "normal", is_intro_skipped = true,
        screen_width = 1600, screen_height = 900, native_ui_scale_percent = 100
    }))
    check(client:SetTimeout(90000))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    check(scenario.Sleep(7500))
    must(client.UI:Screenshot("arsenal-holiday"))
    must(client.Scene:Set(scene.Navigation))
    must(client.Scene:Wait(scene.Navigation))
    check(scenario.Sleep(3000))
    must(client.UI:Screenshot("navigation"))
    must(client.Scene:Set(scene.Arsenal))
    must(client.Scene:Wait(scene.Arsenal))
    check(scenario.Sleep(6000))
    must(client.UI:Screenshot("arsenal-return"))
end
