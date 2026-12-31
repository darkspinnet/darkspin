#include "hook.h"
#include "destination/ui.h"

typedef unsigned char (FANG_THISCALL *member_fn)(void*, void*, const char*, map_value*, int);
typedef unsigned char (FANG_THISCALL *invoke_fn)(map_value*, const char*, map_value*, const map_value*, unsigned);
typedef void (FANG_THISCALL *release_fn)(map_value*);
static member_fn get_member, set_member;
static invoke_fn invoke;
static release_fn release;

void fang_destination_init(BYTE* base) {
    get_member = (member_fn)(base + 0x14DAE0);
    set_member = (member_fn)(base + 0x14B510);
    invoke = (invoke_fn)(base + 0x15A0);
    release = (release_fn)(base + 0x17C0);
}

static map_value number(double n) {
    return (map_value){.type = 3, .data.number = n};
}

static map_value flag(int b) {
    return (map_value){.type = 2, .data.is_true = !!b};
}

static map_value text(const char* s) {
    return (map_value){.type = 4, .data.text = s};
}

static int valid(map_value* clip) {
    unsigned type = clip->type & 0x8f;
    return clip->object_interface && type >= 6 && type <= 8;
}

static int get(map_value* clip, const char* name, map_value* out) {
    return valid(clip) && get_member(clip->object_interface, clip->data.object, name,
        out, (clip->type & 0x8f) == 8);
}

static void set(map_value* clip, const char* name, map_value property) {
    if (valid(clip)) set_member(clip->object_interface, clip->data.object,
        name, &property, (clip->type & 0x8f) == 8);
}

static double read_number(map_value* clip, const char* name) {
    map_value property = {0};
    double n = 0;
    if (get(clip, name, &property)) {
        if ((property.type & 0x8f) == 3) n = property.data.number;
        if ((property.type & 0x8f) == 2) n = property.data.is_true;
    }
    release(&property);
    return n;
}

// Use the movie's own radio buttons, detached from the Campaign/PvP group.
static int attach(map_value* root, const char* symbol, const char* name, int depth, map_value* button) {
    map_value args[] = {text(symbol), text(name), number(depth)};
    map_value up = text("up");
    if (get(root, name, button) && valid(button)) return 1;
    release(button);
    *button = (map_value){0};
    invoke(root, "attachMovie", NULL, args, 3);
    if (!get(root, name, button) || !valid(button)) return 0;
    set(button, "_visible", flag(0));
    set(button, "disableFocus", flag(1));
    // Let labels scale with their parent instead of resizing them a second time.
    set(button, "disableConstraints", flag(1));
    set(button, "bindingEnabled", flag(0));
    set(button, "group", (map_value){.type = 1});
    set(button, "toggle", flag(1));
    set(button, "disabled", flag(0));
    invoke(button, "gotoAndStop", NULL, &up, 1);
    invoke(button, "onLoadImpl", NULL, NULL, 0);
    invoke(button, "setState", NULL, &up, 1);
    return 1;
}

static void place(map_value* clip, double x, double scale, int visible) {
    set(clip, "_x", number(x));
    set(clip, "_xscale", number(scale));
    set(clip, "_visible", flag(visible));
}

static void submenu_title(map_value* root, int visible, double alpha) {
    map_value title = {0};
    map_value args[] = {text("txtMMHdr"), text("fangModeTitle"), number(18014)};
    if ((!get(root, "fangModeTitle", &title) || !valid(&title)) && visible) {
        release(&title);
        title = (map_value){0};
        invoke(root, "attachMovie", NULL, args, 3);
        if (!get(root, "fangModeTitle", &title) || !valid(&title)) goto done;
        invoke(&title, "onLoadImpl", NULL, NULL, 0);
        set(&title, "_x", number(184.65));
        set(&title, "_y", number(8.5));
        set(&title, "text", text(fang_text("DARKSPIN")));
    }
    set(&title, "_visible", flag(visible));
    set(&title, "_alpha", number(alpha));
done:
    release(&title);
}

static void hide(map_value* root, const char* name) {
    map_value clip = {0};
    if (get(root, name, &clip)) set(&clip, "_visible", flag(0));
    release(&clip);
}

// Preserve the client's localized tip across the submenu.
static void caption(map_value* label, const char* replacement) {
    map_value original = {0};
    if (!valid(label)) return;
    if (replacement) {
        if (!read_number(label, "fangHasCaption") && get(label, "text", &original)) {
            set(label, "fangCaption", original);
            set(label, "fangHasCaption", flag(1));
        }
        set(label, "text", text(fang_text(replacement)));
    } else if (read_number(label, "fangHasCaption") && get(label, "fangCaption", &original)) {
        set(label, "text", original);
        set(label, "fangHasCaption", flag(0));
    }
    release(&original);
}

static void captions(map_value* root, int submenu) {
    map_value tips = {0}, tip = {0};
    if (get(root, "rotatingTooltips", &tips) && get(&tips, "TipText", &tip)) {
        caption(&tip, submenu ? "Survive waves of enemies for 10 minutes" : NULL);
    }
    release(&tips);
    release(&tip);
}

static int connect_pvp(map_value* controller, map_value* middle) {
    if (read_number(middle, "fangBound")) return 1;
    map_value args[] = {text("click"), *controller, text("OnPvPClicked")};
    set(middle, "toggle", flag(0));
    if (!invoke(middle, "addEventListener", NULL, args, 3)) return 0;
    set(middle, "fangBound", flag(1));
    return 1;
}

// Build 103 reuses the unnamed Home border on the difficulty timeline.
// Transform a copy so the authored instance can keep following its keyframes.
static void home_border(map_value* root, int active, int submenu, double alpha, double offset) {
    map_value border = {0}, copy = {0}, depth = number(395 - 16384);
    map_value args[] = {text("fangBorder"), number(18009)};
    invoke(root, "getInstanceAtDepth", &border, &depth, 1);
    get(root, "fangBorder", &copy);
    if (!active || !valid(&border)) {
        set(&copy, "_visible", flag(0));
        if (valid(&copy)) set(&border, "_visible", flag(1));
        goto done;
    }
    if (!valid(&copy)) {
        release(&copy);
        copy = (map_value){0};
        invoke(&border, "duplicateMovieClip", NULL, args, 2);
        if (!get(root, "fangBorder", &copy) || !valid(&copy)) goto done;
    }
    set(&border, "_visible", flag(0));
    place(&copy, (submenu ? 332 : 188) + offset, submenu ? 266 : 490, 1);
    set(&copy, "_y", number(125.85));
    set(&copy, "_yscale", number(150.21));
    set(&copy, "_alpha", number(alpha));
done:
    release(&copy);
    release(&border);
}

// The native button registers its label before we resize it. Otherwise CLIK
// counter-scales the text on every rollover and pushes it into PvP.
static void campaign_label(map_value* campaign) {
    map_value field = {0}, constraints = {0};
    set(campaign, "disableConstraints", flag(1));
    if (get(campaign, "textField", &field) && valid(&field)) {
        if (get(campaign, "constraints", &constraints) && valid(&constraints))
            invoke(&constraints, "removeElement", NULL, &field, 1);
        set(&field, "_xscale", number(100));
        set(&field, "_x", number(26.9));
    }
    release(&field);
    release(&constraints);
}

// Build 103 replaces both buttons on frame 21 and places LevelChooser on 24.
// Keep the entire row together through MainIntro, HomeOutro and HomeIntro.
static void destination_row(map_value* root, map_value* campaign, map_value* middle, map_value* more,
    int frame, int visible, double alpha, double offset) {
    map_value field = {0};
    if (frame < 21) {
        alpha = frame < 15 ? 0 : (frame - 14) * 100.0 / 7;
    } else if (frame >= 30 && frame <= 38) {
        double t = (38 - frame) / 8.0;
        alpha = 100 * t * t;
        offset = -231 * (1 - t * t);
    } else if (frame >= 88 && frame <= 97) {
        double t = (97 - frame) / 9.0;
        alpha = 100 * (1 - t * t);
        offset = 239 * t * t;
    }
    if (frame >= 13) home_border(root, 1, !visible, frame < 21 ? 100 : alpha, offset);
    set(campaign, "_alpha", number(alpha));
    set(middle, "_alpha", number(alpha));
    set(more, "_alpha", number(alpha));
    place(campaign, 199 + offset, 80, visible);
    place(middle, 424 + offset, 94, visible);
    set(middle, "_yscale", number(138));
    set(middle, "_y", number(79));
    if (get(middle, "textField", &field)) {
        set(&field, "_yscale", number(91));
        set(&field, "_y", number(102.5));
    }
    release(&field);
    place(more, 575 + offset, 80, visible);
    set(more, "_y", number(107));
}

void fang_destination_update(map_value* controller, map_value* root, int is_home) {
    map_value campaign = {0}, pvp = {0}, locked = {0}, more = {0}, survival = {0};
    map_value back = {0}, middle = {0}, label = {0};
    map_value chooser = {0}, invasion = {0}, onslaught = {0};
    int submenu, screen, disabled, frame, locked_pvp, motion, moving, ready;
    double alpha = 100, offset = 0;
    if (!valid(root)) return;
    frame = (int)read_number(root, "_currentframe");
    if (!is_home && !(frame >= 1 && frame <= 23) && !(frame >= 25 && frame <= 38) &&
        !(frame >= 88 && frame <= 97)) {
        if (read_number(root, "fangDestination")) {
            captions(root, 0);
            hide(root, "fangModes");
            hide(root, "fangSurvival");
            hide(root, "fangBack");
            hide(root, "fangPvP");
            hide(root, "fangModeTitle");
            home_border(root, 0, 0, 0, 0);
            set(root, "fangMotion", number(0));
            set(root, "fangDestination", number(0));
        }
        return;
    }
    if (!get(root, "btnMM1", &campaign) || !valid(&campaign) ||
        !get(root, "btnMM2", &pvp) || !valid(&pvp)) goto done;
    if (!attach(root, "modeButtonRgtMC", "fangModes", 18010, &more) ||
        !attach(root, "btnsubMenu2", "fangSurvival", 18011, &survival) ||
        !attach(root, "btnsubMenuBack2", "fangBack", 18012, &back) ||
        !attach(root, "modeButtonMidShortMC", "fangPvP", 18013, &middle) ||
        !connect_pvp(controller, &middle)) goto done;
    screen = (int)read_number(root, "fangDestination");
    submenu = screen >= 2;
    motion = (int)read_number(root, "fangMotion");
    ready = is_home && frame == 24;
    disabled = read_number(&campaign, "disabled") != 0;
    if (read_number(&more, "selected")) {
        set(&more, "selected", flag(0));
        if (ready && !motion && !submenu && !disabled) {
            motion = 1;
            set(root, "fangStarted", number(GetTickCount()));
        }
    }
    if (read_number(&back, "selected")) {
        set(&back, "selected", flag(0));
        if (ready && !motion && submenu) {
            motion = -1;
            set(root, "fangStarted", number(GetTickCount()));
        }
    }
    // Match the eight-frame HomeOutro and nine-frame HomeIntro at 30 fps
    // without advancing the native timeline into campaign selection.
    moving = 0;
    if (motion) {
        DWORD elapsed = GetTickCount() - (DWORD)read_number(root, "fangStarted");
        moving = ready && elapsed < 567;
        submenu = ready && (motion > 0 ? elapsed >= 267 : elapsed < 267);
        if (moving && elapsed < 267) {
            double t = 1 - elapsed / 267.0;
            alpha = 100 * t * t;
            offset = -motion * 231 * (1 - t * t);
        } else if (moving) {
            double t = (567 - elapsed) / 300.0;
            alpha = 100 * (1 - t * t);
            offset = motion * 239 * t * t;
        }
        set(root, "fangMotion", number(moving ? motion : 0));
        set(&campaign, "enabled", flag(!moving && !disabled));
    }
    if (read_number(&survival, "selected")) {
        set(&survival, "selected", flag(0));
        if (submenu && ready && !motion && !disabled && !read_number(controller, "mbJoiningGame")) {
            if (read_number(controller, "mbTransactionsProcessing") ||
                !read_number(controller, "mbPartyMembersReadyToStartGame")) {
                invoke(controller, "OnCampaignClicked", NULL, NULL, 0);
                goto done;
            }
            // Selection 73 is consumed by ResetGame before campaign indexing.
            double difficulty = read_number(controller, "mCurrentDifficulty");
            set(controller, "mSelectedGameType", number(2));
            set(controller, "mCurrentDifficulty", number(73));
            trace_client_state("destination_survival_start", 1);
            invoke(controller, "OnPlayClicked", NULL, NULL, 0);
            set(controller, "mCurrentDifficulty", number(difficulty));
            goto done;
        }
    }
    locked_pvp = read_number(&pvp, "disabled") != 0;
    if (read_number(&middle, "disabled") != locked_pvp)
        set(&middle, "disabled", flag(locked_pvp));
    set(&middle, "enabled", flag(!locked_pvp && ready && !moving));
    get(root, "PvpInvisibleBtn", &locked);
    if (submenu) set(&locked, "_visible", flag(0));
    if (read_number(&more, "disabled") != (!submenu && disabled))
        set(&more, "disabled", flag(!submenu && disabled));
    if (!motion && screen && frame == read_number(root, "fangLayoutFrame")) goto done;
#if FANG_SCENARIO
    if (!motion) trace_client_state("destination_layout_frame", frame);
#endif
    set(root, "fangLayoutFrame", number(frame));
    set(&pvp, "_visible", flag(0));
    if (!moving) {
        campaign_label(&campaign);
        if (get(&pvp, "label", &label) && (label.type & 0x8f) == 4)
            set(&middle, "label", label);
        set(&more, "label", text(fang_text("DARKSPIN")));
        set(&back, "label", text(fang_text("BACK")));
        set(&survival, "label", text(fang_text("SURVIVAL")));
    }
    destination_row(root, &campaign, &middle, &more, frame, !submenu, alpha, offset);
    place(&locked, 387, 80, !moving && !submenu && locked_pvp);
    get(root, frame < 24 ? "LevelChoice" : "LevelChooser", &chooser);
    set(&chooser, "_x", number(327 + offset));
    if (frame == 24) set(&chooser, "_alpha", number(alpha));
    if (screen && frame != 24) goto done;
    if (!screen || submenu != (screen == 2)) captions(root, submenu);
    submenu_title(root, submenu, alpha);
    // Build 103 Home uses a 234.5-unit stride and a separate locked-PvP hit area.
    get(root, "btnInvasionInvisible", &invasion);
    get(root, "btnOnslaughtInvisible", &onslaught);
    set(&chooser, "_visible", flag(!submenu));
    set(&invasion, "_x", number(237));
    set(&onslaught, "_x", number(183));
    set(&invasion, "_visible", flag(!submenu && !moving));
    set(&onslaught, "_visible", flag(!submenu && !moving));
    set(&back, "_y", number(-29.8));
    set(&back, "_alpha", number(alpha));
    place(&back, 177.25, 100, submenu);
    set(&survival, "_y", number(107));
    set(&survival, "_alpha", number(alpha));
    place(&survival, 365 + offset, 100, submenu);
    set(root, "fangDestination", number(submenu ? 2 : 1));
    if (!screen || submenu != (screen == 2)) trace_client_state("destination_screen", submenu ? 2 : 1);
done:
    release(&back); release(&middle); release(&label);
    release(&campaign); release(&pvp); release(&locked); release(&more);
    release(&survival); release(&chooser); release(&invasion); release(&onslaught);
}
