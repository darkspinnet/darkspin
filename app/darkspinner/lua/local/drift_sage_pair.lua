---Two real peers observe Sage Alpha's passive helpers in one ordinary mission.
---Collection only: independently map helper lifetimes in each native capture.
local must,check = scenario.Must,scenario.Check
local function log(message) check(scenario.Log("SAGE_PAIR t=" .. scenario.Time() .. " " .. message)) end
local function point(p) return p and string.format("%.5f,%.5f,%.5f",p.x,p.y,p.z) or "unavailable" end
local function distance(a,b) local x,y=a.x-b.x,a.y-b.y return math.sqrt(x*x+y*y) end

local function pin(client,noun)
    local world = must(client.World:SnapshotLiving())
    local receipt = must(client.World:SnapshotNative())
    local native = receipt.gameplay_state
    if world.hero.noun ~= noun or not receipt.is_processed or not native or not native.is_available
        or not native.is_world_active or not native.is_rig_observed or not native.is_rig_ready or not native.position
        or not native.controlled_handle then error("native peer deployment unavailable") end
    local peer={client=client,noun=noun,pid=client.PID,instance=client.InstanceID,user=world.user_id,
        game=world.game_id,zone=world.zone_generation,peer=world.peer_generation,
        transport=world.transport_generation,owner=world.hero.object_id,handle=native.controlled_handle}
    log("pin pid=" .. peer.pid .. " instance=" .. peer.instance .. " game=" .. peer.game
        .. " zone=" .. peer.zone .. " owner=" .. peer.owner .. " handle=" .. peer.handle .. " noun=" .. noun)
    return peer
end

local function read(peer)
    local process=must(peer.client:Snapshot())
    local world=must(peer.client.World:SnapshotLiving())
    local receipt=must(peer.client.World:SnapshotNative())
    local n=receipt.gameplay_state
    if not process.is_running or process.pid ~= peer.pid or process.instance_id ~= peer.instance
        or world.user_id ~= peer.user or world.game_id ~= peer.game or world.zone_generation ~= peer.zone
        or world.peer_generation ~= peer.peer or world.transport_generation ~= peer.transport
        or world.hero.object_id ~= peer.owner or world.hero.noun ~= peer.noun
        or not receipt.is_processed or receipt.pid ~= peer.pid or receipt.instance_id ~= peer.instance
        or not n or not n.is_available or not n.is_world_active or n.controlled_handle ~= peer.handle
        or not n.position then error("peer native/world/lifetime identity changed") end
    log("sample owner=" .. peer.owner .. " handle=" .. peer.handle .. " frame=" .. n.frame_sequence
        .. " tick=" .. tostring(receipt.completed_tick_ms) .. " server_at=" .. world.captured_at
        .. " native=" .. point(n.position) .. " sampled=" .. point(world.hero.movement_position))
    return world,n
end

local function ready(n)
    local g=n.input_gate
    return g and g.is_available and g.controlled_handle == n.controlled_handle
        and g.frame_sequence == n.frame_sequence and g.owner_thread_id == n.owner_thread_id
        and g.is_client_attribute_cache and g.hit_point and g.hit_point > 0
        and g.immobilized and g.immobilized <= 0 and g.rooted and g.rooted <= 0
        and g.active_definition == 0 and g.response_definition == 0 and g.queued_definition == 0
        and g.pending_movement_active == 0
end

local function observe(peers,duration)
    local deadline=scenario.Time()+duration
    repeat
        for _,peer in ipairs(peers) do read(peer) end
        check(scenario.Sleep(200))
    until scenario.Time() >= deadline
end

local function capture(peer,label)
    read(peer)
    local report=must(peer.client.Diagnostics:Capture("sage-pair-" .. label))
    if not report.snapshot or not report.snapshot.is_complete then error("full owned peer raw evidence unavailable") end
    log("capture owner=" .. peer.owner .. " phase=" .. label .. " request=" .. report.snapshot.request
        .. " manifest=" .. report.manifest_path .. "; independent sequential samples, not atomic")
end

local function captureBoth(peers,label)
    log("boundary=" .. label)
    check(scenario.Parallel({
        sage=function() capture(peers[1],label .. "-sage") end,
        observer=function() capture(peers[2],label .. "-observer") end,
    }))
end

local function route(peer,origin,requested)
    local path=must(peer.client.World:Path(origin,requested))
    local goal=path.goal and path.goal.position
    if not path.is_available or not path.is_complete or path.is_truncated or not goal
        or distance(goal,requested) > .5 or not path.points or #path.points < 2 then return nil end
    local projection=must(peer.client.World:Project(goal)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then return nil end
    local length=distance(origin,goal)
    for _,p in ipairs(path.points) do
        if length > 0 and math.abs((goal.x-origin.x)*(p.y-origin.y)-(goal.y-origin.y)*(p.x-origin.x))/length > .5 then return nil end
    end
    log("route origin=" .. point(origin) .. " requested=" .. point(requested) .. " goal=" .. point(goal))
    return goal
end

local function move(peers,label,requested)
    local peer=peers[1]
    local deadline=scenario.Time()+6000
    local world,native
    repeat
        world,native=read(peer)
        if ready(native) then break end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    if not ready(native) then error("necessary native input operands unavailable; no input submitted") end
    local origin=world.hero.is_movement_available and world.hero.movement_position
    if not origin or distance(origin,native.position) > .75 then error("sampled/native origin unavailable") end
    local goal=route(peer,origin,requested)
    if not goal then error("complete visible ordinary route unavailable") end
    world,native=read(peer)
    if not ready(native) or distance(origin,native.position) > .5 then error("input prerequisites changed") end
    log("ordinary_input=" .. label .. " goal=" .. point(goal) .. "; necessary gates do not prove input admission")
    local receipt=must(peer.client.World:Click(goal))
    local input=receipt.gameplay_click
    if not receipt.is_processed or not input or not input.is_press_poll_observed
        or not input.is_release_poll_observed or not input.is_native_ground_query_success
        or input.retained_handle ~= 0 then error("ordinary ground input unavailable; no replay") end
    captureBoth(peers,label .. "-moving")
    deadline=scenario.Time()+12000
    local arrived,hasMotion=false,false
    repeat
        world,native=read(peer)
        read(peers[2])
        local sampled=world.hero.is_movement_available and world.hero.movement_position
        if distance(native.position,origin)>1 then hasMotion=true end
        if sampled and distance(native.position,goal)<=.75 and distance(sampled,goal)<=.75 then arrived=true break end
        check(scenario.Sleep(200))
    until scenario.Time()>=deadline
    if not arrived or not hasMotion then error("actual native and sampled Sage owner arrival unavailable") end
    observe(peers,3500)
    captureBoth(peers,label .. "-settled")
end

return function()
    check(scenario.RequireAPI(1))
    local server=must(scenario.StartServer({}))
    local sageProfile=must(server:CreateProfile({name="sage-pair",hero_nouns={749013658,647027626,1667741389},chain_progression=1}))
    local observerProfile=must(server:CreateProfile({name="sage-observer",hero_nouns={1667741389,3618328019,647027626},chain_progression=1}))
    local sage=must(sageProfile:Launch({client_id="sage-pair",launch_mode="normal",screen_width=1280,screen_height=720,native_ui_scale_percent=100,timeout_ms=90000}))
    local observer=must(observerProfile:Launch({client_id="sage-observer",launch_mode="detached",screen_width=1280,screen_height=720,native_ui_scale_percent=100,timeout_ms=90000}))
    must(sage:Login());must(observer:Login())
    must(sage.Scene:Wait(scene.Arsenal));must(observer.Scene:Wait(scene.Arsenal))
    for _,client in ipairs({sage,observer}) do
        local config=must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
        if config.run_seed ~= 104729 or not config.is_ambient_population_suppressed
            or config.pid ~= client.PID or config.instance_id ~= client.InstanceID then
            error("exact owned shared mission seed unavailable")
        end
    end
    must(sage.Party:Create("sage-pair-party"));must(sage.Party:Invite(observer));must(observer.Party:Join(sage))
    must(sage.Scene:Set(scene.Navigation));must(sage.Mission:Select(1))
    local started=must(sage.Mission:Start())
    local other=must(observer.Mission:WaitDeployment())
    if started.observation.state.game_id ~= other.state.game_id then error("peers deployed into different games") end
    must(sage.Mission:WaitDeploymentReady());must(observer.Mission:WaitDeploymentReady())
    check(scenario.Parallel({sage=function() must(sage.Mission:Continue()) end,observer=function() must(observer.Mission:Continue()) end}))
    must(sage.Mission:Wait());must(observer.Mission:Wait())
    must(sage.World:Ready());must(observer.World:Ready())
    local peers={pin(sage,749013658),pin(observer,1667741389)}
    if peers[1].game ~= peers[2].game or peers[1].owner == peers[2].owner then error("shared game/different owned heroes unavailable") end
    log("real passive Sage deployment; helper owner/server IDs and each peer's native full handles require raw association evidence")
    captureBoth(peers,"birth");observe(peers,3500);captureBoth(peers,"ready")
    local world,native=read(peers[1])
    local origin=world.hero.is_movement_available and world.hero.movement_position
    if not origin or distance(origin,native.position)>.75 then error("native and sampled route origin unavailable") end
    local goal
    for _,offset in ipairs({{6,0},{0,6},{-6,0},{0,-6}}) do
        goal=route(peers[1],origin,{x=origin.x+offset[1],y=origin.y+offset[2],z=origin.z})
        if goal and distance(origin,goal)>=5.99 then break end
        goal=nil
    end
    if not goal then error("ordinary6m route prerequisite unavailable") end
    move(peers,"straight",goal);move(peers,"return",origin)
    log("COLLECTION_COMPLETE; compare both peers' actual helper poses/IDs/timestamps with server; no native parity assertion")
end
