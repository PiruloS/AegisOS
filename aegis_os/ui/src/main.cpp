#include "backupscreens.hpp"
#include "displayfit.hpp"
#include "choicelist.hpp"
#include "reslist.hpp"
#include "qrlayout.hpp"
#include "importui.hpp"
#include "r3tv.hpp"
#include "advscreens.hpp"
#include "retrologic.hpp"
#include "syslogic.hpp"
#include "audioin.hpp"
#include "keymap.hpp"
#include "powerkey.hpp"
#include "updatescreens.hpp"
#include "driverslogic.hpp"
#include "design.hpp"
#include "gameview.hpp"
#include "settingsmenu.hpp"
#include "fitscreen.hpp"
#include "gamelist.hpp"
#include "hintbar.hpp"
#include "homehub.hpp"
#include "osk.hpp"
#include "searchlogic.hpp"
#include "wizard.hpp"
#include "padnav.hpp"
#include "padscreens.hpp"
#include "status.hpp"

#include <SDL2/SDL.h>
#include <SDL2/SDL_image.h>
#include <SDL2/SDL_ttf.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <ctime>
#include <cerrno>
#include <condition_variable>
#include <deque>
#include <fcntl.h>
#include <fstream>
#include <functional>
#include <list>
#include <map>
#include <mutex>
#include <poll.h>
#include <set>
#include <unordered_map>
#include <string>
#include <sys/socket.h>
#include <sys/time.h>
#include <sys/un.h>
#include <thread>
#include <unistd.h>
#include <vector>

namespace {

using aegis::Color;

constexpr const char* kDefaultSocket = "/tmp/aegisd.sock";
constexpr const char* kUiStatusFile = "/tmp/aegis_ui_status.json";

enum class ScreenMode {
    STREAMING,
    ARCADE_WHEEL,
    ARCADE_GAMES,
    ALL_APPS,
};

enum class ModalKind {
    NONE,
    SETTINGS,
    QUICK_DOCK,
    WEB_HINT,
    HARDWARE,
    CUSTOMIZE,
    INSTALLER,
    ROM_EXPLORER,
    CONTEXT_MENU,
    SETUP_WIZARD,
    PENDING,          // installs / settings from a USB bundle or a link waiting to be accepted
    DISPLAY_CONFIRM,  // "keep this screen setup?" countdown after a screen change
    PAD_WIZARD,       // "press the button for: accept / back / mode / menu"
    HEALTH,           // "system status": traffic lights with plain advice
    HELP,             // "how to use": the buttons of the pad in the user's hands
    PADS,             // "pads and players": order 1 to 4, mapping of unknown pads, swap A/B (padscreens.hpp)
    BACKUP,           // back up / restore to a USB drive, and the safe-mode screen (backupscreens.hpp)
    UPDATE,           // update the installed system from a USB drive, or go back (updatescreens.hpp)
    ADV,              // wave 7 list screens: game settings, buttons, energy, network, sound, system (advscreens.hpp)
    FIT_TEST,         // 0.9.0: "Ajustar a la pantalla": frame and arrows on the 4 corners, 0 to 15 % (fitscreen.hpp)
};

struct TextureCache {
    static constexpr size_t kMaxCachedImages = 48;
    SDL_Renderer* ren = nullptr;
    std::map<std::string, SDL_Texture*> imgs;
    // LRU in O(1): the list keeps the order (front = oldest), the map points into it (B1).
    std::list<std::string> lru;
    std::unordered_map<std::string, std::list<std::string>::iterator> lru_pos;
    std::unordered_map<std::string, Uint32> null_at;  // when a non-pinned image failed to load (L-2)

    // Preload: a helper thread decodes the files (IMG_Load only). Textures are always made on the main thread.
    std::mutex pre_mu;
    std::condition_variable pre_cv;
    std::deque<std::string> pre_todo;
    std::set<std::string> pre_seen;                       // queued or decoded, not yet used
    std::unordered_map<std::string, SDL_Surface*> pre_done;
    std::thread pre_thread;
    bool pre_stop = false;
    SDL_Texture* qr_tex = nullptr;
    std::string qr_key;
    SDL_Texture* dynamic_backdrop = nullptr;
    std::string dynamic_bd_path;
    int width = 0;
    int height = 0;

    ~TextureCache() { stop_preload(); }

    static bool is_pinned_icon(const std::string& p) {
        return p.find("app_icons/") != std::string::npos ||
               p.find("logo.png") != std::string::npos ||
               p.find("systems/") != std::string::npos;
    }

    SDL_Texture* get_image(const std::string& path) {
        if (path.empty()) return nullptr;
        auto it = imgs.find(path);
        if (it != imgs.end()) {
            // L-2: a cover that failed to load is retried after 5 s (it may have been downloaded since).
            bool retry = false;
            if (!it->second && !is_pinned_icon(path)) {
                auto na = null_at.find(path);
                retry = na == null_at.end() || SDL_GetTicks() - na->second >= 5000;
            }
            if (!retry) {
                auto lp = lru_pos.find(path);
                if (lp != lru_pos.end()) lru.splice(lru.end(), lru, lp->second);  // O(1): move to the newest end
                return it->second;
            }
            auto lp = lru_pos.find(path);
            if (lp != lru_pos.end()) {
                lru.erase(lp->second);
                lru_pos.erase(lp);
            }
            null_at.erase(path);
            imgs.erase(it);
        }
        SDL_Surface* surf = nullptr;
        bool decoded = false;
        {
            std::lock_guard<std::mutex> lk(pre_mu);
            auto d = pre_done.find(path);
            if (d != pre_done.end()) {
                surf = d->second;
                pre_done.erase(d);
                decoded = true;
            }
            pre_seen.erase(path);  // a job still queued for this path will drop its result
        }
        if (!decoded) surf = IMG_Load(path.c_str());
        SDL_Texture* tex = nullptr;
        if (surf) {
            tex = SDL_CreateTextureFromSurface(ren, surf);
            SDL_FreeSurface(surf);
        }
        imgs[path] = tex;  // a missing file is remembered as null; covers are retried after 5 s (L-2)
        if (!tex && !is_pinned_icon(path)) null_at[path] = SDL_GetTicks();
        if (!is_pinned_icon(path)) {
            lru.push_back(path);
            lru_pos[path] = std::prev(lru.end());
            while (lru.size() > kMaxCachedImages) {
                std::string old = lru.front();
                lru.pop_front();
                lru_pos.erase(old);
                null_at.erase(old);
                auto oit = imgs.find(old);
                if (oit != imgs.end()) {
                    if (oit->second) SDL_DestroyTexture(oit->second);
                    imgs.erase(oit);
                }
            }
        }
        return tex;
    }

    // Ask a helper thread to decode a cover that is about to scroll into view. Cheap to call every frame.
    void preload(const std::string& path) {
        if (path.empty() || imgs.count(path)) return;
        {
            std::lock_guard<std::mutex> lk(pre_mu);
            if (pre_stop || pre_seen.count(path)) return;
            if (pre_seen.size() >= 8) {  // full: drop one decoded cover nobody asked for, else wait
                if (pre_done.empty()) return;
                auto d = pre_done.begin();
                if (d->second) SDL_FreeSurface(d->second);
                pre_seen.erase(d->first);
                pre_done.erase(d);
            }
            pre_seen.insert(path);
            pre_todo.push_back(path);
        }
        if (!pre_thread.joinable()) {
            pre_thread = std::thread([this]() {
                for (;;) {
                    std::string p;
                    {
                        std::unique_lock<std::mutex> lk(pre_mu);
                        pre_cv.wait(lk, [this]() { return pre_stop || !pre_todo.empty(); });
                        if (pre_stop) return;
                        p = pre_todo.front();
                        pre_todo.pop_front();
                    }
                    SDL_Surface* s = IMG_Load(p.c_str());
                    std::lock_guard<std::mutex> lk(pre_mu);
                    if (pre_seen.count(p)) {
                        auto old = pre_done.find(p);  // L-3: free a surface already waiting under this path
                        if (old != pre_done.end() && old->second) SDL_FreeSurface(old->second);
                        pre_done[p] = s;
                    } else if (s) SDL_FreeSurface(s);
                }
            });
        }
        pre_cv.notify_one();
    }

    void stop_preload() {
        {
            std::lock_guard<std::mutex> lk(pre_mu);
            pre_stop = true;
            pre_todo.clear();
        }
        pre_cv.notify_all();
        if (pre_thread.joinable()) pre_thread.join();
        std::lock_guard<std::mutex> lk(pre_mu);
        for (auto& kv : pre_done) if (kv.second) SDL_FreeSurface(kv.second);
        pre_done.clear();
        pre_seen.clear();
    }

    SDL_Texture* get_qr(int size, const std::string& bits, int px_size) {
        std::string key = std::to_string(size) + ":" + std::to_string(px_size) + ":" + bits;
        if (key == qr_key && qr_tex) return qr_tex;
        if (qr_tex) SDL_DestroyTexture(qr_tex);
        qr_tex = aegis::make_qr_texture(ren, size, bits, px_size);
        qr_key = key;
        return qr_tex;
    }

    SDL_Texture* get_game_backdrop(const std::string& path) {
        if (path.empty()) return nullptr;
        if (path == dynamic_bd_path && dynamic_backdrop) return dynamic_backdrop;
        if (dynamic_backdrop) {
            SDL_DestroyTexture(dynamic_backdrop);
            dynamic_backdrop = nullptr;
        }
        dynamic_bd_path = path;
        dynamic_backdrop = aegis::make_backdrop_tex(ren, path, width, height, aegis::ARCADE_BLUE);
        return dynamic_backdrop;
    }

    void clear_dynamic() {
        for (const auto& p : lru) {
            auto it = imgs.find(p);
            if (it != imgs.end()) {
                if (it->second) SDL_DestroyTexture(it->second);
                imgs.erase(it);
            }
        }
        lru.clear();
        lru_pos.clear();
        null_at.clear();
        {
            std::lock_guard<std::mutex> lk(pre_mu);
            for (auto& kv : pre_done) {
                if (kv.second) SDL_FreeSurface(kv.second);
                pre_seen.erase(kv.first);
            }
            pre_done.clear();
        }
        if (dynamic_backdrop) {
            SDL_DestroyTexture(dynamic_backdrop);
            dynamic_backdrop = nullptr;
            dynamic_bd_path.clear();
        }
    }

    void clear() {
        for (auto& kv : imgs) {
            if (kv.second) SDL_DestroyTexture(kv.second);
        }
        imgs.clear();
        lru.clear();
        lru_pos.clear();
        null_at.clear();
        stop_preload();
        if (qr_tex) SDL_DestroyTexture(qr_tex);
        qr_tex = nullptr;
        if (dynamic_backdrop) SDL_DestroyTexture(dynamic_backdrop);
        dynamic_backdrop = nullptr;
    }
};

std::string find_asset(const std::string& name) {
    if (const char* env = std::getenv("AEGIS_ASSETS_DIR")) {
        std::string p = std::string(env) + "/" + name;
        if (::access(p.c_str(), R_OK) == 0) return p;
    }
    const char* dirs[] = {
        "/usr/local/share/aegis/assets",
        "/mnt/sda1/aegis/assets",
        "assets",
        "../assets",
    };
    for (const char* d : dirs) {
        std::string p = std::string(d) + "/" + name;
        if (::access(p.c_str(), R_OK) == 0) return p;
    }
    return "";
}

// Commands that can really take seconds on the daemon side (scans, mounts, copies, installs) get 12 s.
// Everything else gets 3 s so a stuck daemon never freezes the screen for long (A2).
constexpr int kShortLimitMs = 3000;
constexpr int kScanLimitMs = 12000;
// L-7: listing the backups reads every manifest of a (maybe slow) USB drive inside the daemon.
constexpr int kBackupListLimitMs = 20000;
constexpr int kConnectLimitMs = 2000;
// L-5: pair + trust + connect of a Bluetooth pad can add up to ~60 s in the daemon; 30 s is the most the TV waits.
constexpr int kBtConnectLimitMs = 30000;
// Wave 7: asking GitHub for the last release (up to 25 s in the daemon) and the time server (up to 25 s).
constexpr int kNetLimitMs = 32000;

bool is_slow_cmd(const std::string& req) {
    static const char* const kSlow[] = {
        "hw_wifi_scan", "hw_wifi_connect", "hw_bt_scan", "hw_bt_connect", "hw_bt_disconnect", "hw_status",
        "hw_autodetect", "arcade_scrape", "arcade_usb_import", "diag_export", "bundle_usb_scan", "explorer_browse",
        "explorer_volumes", "explorer_import", "install_disks", "install_start", "backup", "app_install_native",
        "app_import_manifest", "launch_app", "apps_add_streaming", "apps_add_media_server", "arcade_classify",
        // W5 fix M-3: each one is followed by a status read and runs in the background lane.
        "regen_pin", "setup_complete", "set_access",
        // Wave 4a: approving a package copies files; the backup jobs start at once but read the USB drive to list.
        "pending_approve", "backup_list", "backup_usb", "restore_plan", "restore_apply",
        // M-3: each of these makes the daemon list the pads (aegis-ui --list-pads, up to 4 s, twice for a swap).
        "pads_report", "pad_save_mapping", "pad_clear_mapping", "pad_swap_ab_global", "pad_swap_ab",
        "set_player_order", "swap_players", "clear_player_order",
        // Wave 7: these wait for the network, a program of the system or the disk.
        "hw_net_test", "hw_wifi_saved", "hw_wifi_forget", "hw_bt_forget", "hw_audio_test", "sys_storage", "sys_usb_eject",
        "sys_logs", "sys_reset_settings", "sys_time_sync", "update_net_check", "update_net_download", "update_pkg_sig",
        "sys_about", "retro_prefs_get", "retro_caps", "audio_input_test",
    };
    for (const char* c : kSlow) {
        if (req.find(std::string("\"cmd\":\"") + c + "\"") != std::string::npos) return true;
    }
    return false;
}

// One request, one answer. Never blocks longer than the limit: connect waits at most 2 s (non-blocking + poll),
// writes and reads are bounded by SO_SNDTIMEO / SO_RCVTIMEO and by one overall deadline.
// L-5: a lane publishes the fd it is waiting on so that stop() can shutdown() it and end the wait at once.
struct FdSlot {
    std::mutex mu;
    int fd = -1;
    bool closing = false;
    void abort_wait() {
        std::lock_guard<std::mutex> lk(mu);
        closing = true;
        if (fd >= 0) ::shutdown(fd, SHUT_RDWR);  // the owner still closes it
    }
};

// glibc (Ubuntu, -O2) marks system() warn_unused_result and a (void) cast does not silence it; -Werror in CI turned that into an error.
static void sh_quiet(const char* cmd) {
    int rc = std::system(cmd);
    (void)rc;
}

std::string query_unix_socket(const char* sock_path, const std::string& req, FdSlot* slot = nullptr) {
    const int limit_ms = req.find("\"cmd\":\"hw_bt_connect\"") != std::string::npos ? kBtConnectLimitMs
                         : (req.find("\"cmd\":\"update_net_check\"") != std::string::npos ||
                            req.find("\"cmd\":\"sys_time_sync\"") != std::string::npos) ? kNetLimitMs
                         : (req.find("\"cmd\":\"backup_list\"") != std::string::npos || req.find("\"cmd\":\"sys_storage\"") != std::string::npos ||
                            req.find("\"cmd\":\"sys_usb_eject\"") != std::string::npos) ? kBackupListLimitMs
                         : (is_slow_cmd(req) || req == R"({"cmd":"status"})") ? kScanLimitMs  // first load: the whole list (~5 MB)
                         : kShortLimitMs;
    const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(limit_ms);
    auto left_ms = [&]() {
        return int(std::chrono::duration_cast<std::chrono::milliseconds>(deadline - std::chrono::steady_clock::now()).count());
    };
    int fd = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return "";
    timeval tv{limit_ms / 1000, (limit_ms % 1000) * 1000};
    ::setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    ::setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));
    sockaddr_un addr{};
    addr.sun_family = AF_UNIX;
    std::snprintf(addr.sun_path, sizeof(addr.sun_path), "%s", sock_path);
    int fl = ::fcntl(fd, F_GETFL, 0);
    if (fl >= 0) ::fcntl(fd, F_SETFL, fl | O_NONBLOCK);
    // A Unix socket connects at once, or fails with EAGAIN when the daemon's queue is full: retry for up to 2 s.
    const auto connect_until = std::chrono::steady_clock::now() + std::chrono::milliseconds(kConnectLimitMs);
    for (;;) {
        if (::connect(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0) break;
        if (errno == EINTR) continue;
        if (errno == EINPROGRESS) {  // not expected on AF_UNIX, but wait for it if it happens
            pollfd pc{fd, POLLOUT, 0};
            int pr = ::poll(&pc, 1, std::max(0, std::min(kConnectLimitMs, left_ms())));
            int soerr = 0;
            socklen_t sl = sizeof(soerr);
            if (pr > 0 && ::getsockopt(fd, SOL_SOCKET, SO_ERROR, &soerr, &sl) == 0 && soerr == 0) break;
            ::close(fd);
            return "";
        }
        if (errno != EAGAIN || std::chrono::steady_clock::now() >= connect_until) {
            ::close(fd);
            return "";
        }
        ::usleep(20000);
    }
    if (fl >= 0) ::fcntl(fd, F_SETFL, fl);  // back to blocking: reads and writes use the SO_*TIMEO limits
    auto release = [&]() {  // forget the fd before closing it, so stop() never touches a reused number
        if (slot) {
            std::lock_guard<std::mutex> lk(slot->mu);
            slot->fd = -1;
        }
        ::close(fd);
    };
    if (slot) {
        std::lock_guard<std::mutex> lk(slot->mu);
        if (slot->closing) {
            ::close(fd);
            return "";
        }
        slot->fd = fd;
    }
    std::string payload = req + "\n";
    size_t sent = 0;
    while (sent < payload.size()) {
        ssize_t w = ::send(fd, payload.data() + sent, payload.size() - sent, MSG_NOSIGNAL);
        if (w <= 0) {
            if (w < 0 && errno == EINTR) continue;
            release();
            return "";
        }
        sent += size_t(w);
    }
    std::string out;
    char buf[65536];
    while (left_ms() > 0) {
        pollfd pr{fd, POLLIN, 0};
        int rc = ::poll(&pr, 1, left_ms());
        if (rc < 0 && errno == EINTR) continue;
        if (rc <= 0) break;  // overall limit reached
        ssize_t n = ::read(fd, buf, sizeof(buf));
        if (n <= 0) break;
        // B P1-4: look for the end of line only in the new piece (a 5 MB answer was re-scanned on every 8 KB read).
        const bool done = std::memchr(buf, '\n', size_t(n)) != nullptr;
        out.append(buf, size_t(n));
        if (done) break;
    }
    release();
    return out;
}

// A1 (client side). The daemon numbers its game list (games_rev). We send the last number we got (since_rev);
// when it matches, the daemon leaves "games" out and we keep the list we already have. An older daemon that does
// not know the field simply sends everything, and that works too.
struct GamesCache {
    std::mutex mu;
    long long rev = -1;  // -1: nothing cached, ask for the full list
    std::vector<aegis::ArcadeGameItem> games;
};
GamesCache g_games_cache;

long long games_since_rev() {
    std::lock_guard<std::mutex> lk(g_games_cache.mu);
    return g_games_cache.rev;
}

std::string status_request(long long since_rev) {
    if (since_rev < 0) return R"({"cmd":"status"})";
    return "{\"cmd\":\"status\",\"since_rev\":" + std::to_string(since_rev) + "}";
}

aegis::DaemonStatus status_from_raw(const std::string& raw, long long since_rev) {
    if (raw.empty()) return aegis::DaemonStatus{};
    aegis::DaemonStatus st = aegis::parse_daemon_status(raw);
    if (!st.connected) return st;
    std::lock_guard<std::mutex> lk(g_games_cache.mu);
    if (!st.has_games_rev) {            // old daemon: always full, nothing to remember
        g_games_cache.rev = -1;
        g_games_cache.games.clear();
    } else if (st.games_present) {      // full list: remember it
        g_games_cache.rev = st.games_rev;
        g_games_cache.games = st.games;
    } else if (st.games_count == 0) {   // the daemon says the list is really empty (M-2: only then)
        g_games_cache.rev = st.games_rev;
        g_games_cache.games.clear();
    } else {
        // No "games" in the answer. Never turn this into an empty list: a late answer to an older request can
        // arrive after a newer full list was stored (M-2). Keep the cached list; if its revision is not the one
        // the daemon reported, forget the revision so the next request asks for the full list.
        if (g_games_cache.rev != st.games_rev || since_rev < 0) g_games_cache.rev = -1;
        st.games = g_games_cache.games;
        for (auto& g : st.games) {       // favourites live in "state" and can change without a new revision
            g.favorite = std::find(st.favorites.begin(), st.favorites.end(), g.system_key + ":" + g.file_name) != st.favorites.end();
        }
    }
    return st;
}

aegis::DaemonStatus status_fallback() {
    aegis::DaemonStatus st;
    if (const char* home = std::getenv("HOME")) {
        std::ifstream fh(std::string(home) + "/.aegis/state.json");
        if (fh) {
            std::string body((std::istreambuf_iterator<char>(fh)), std::istreambuf_iterator<char>());
            st.boots = int(aegis::detail::extract_int(body, "boots", 0));
            st.restored = aegis::detail::extract_bool(body, "restored", false);
        }
    }
    return st;
}

aegis::DaemonStatus fetch_status(const char* sock_path) {
    const long long since = games_since_rev();
    std::string raw = query_unix_socket(sock_path, status_request(since));
    if (!raw.empty()) return status_from_raw(raw, since);
    return status_fallback();
}

// Background lanes for daemon calls (A2). Lane 0: short commands. Lane 1: scans and other slow ones, so a Wi-Fi
// scan never makes "stop game" wait. The answer is handed to a callback that runs on the main thread, from drain().
class DaemonAsync {
public:
    using Callback = std::function<void(const std::string&)>;

    void start(const char* sock_path) {
        sock_ = sock_path;
        for (int i = 0; i < 2; ++i) lanes_[i].th = std::thread([this, i]() { run(i); });
    }
    void stop() {
        for (auto& l : lanes_) {
            {
                std::lock_guard<std::mutex> lk(l.mu);
                l.stop = true;
                l.q.clear();
            }
            l.cv.notify_all();
            l.fd.abort_wait();  // L-5: do not wait for a slow daemon answer to close
        }
        for (auto& l : lanes_) if (l.th.joinable()) l.th.join();
    }
    // False when the same slow request is already queued or running (a second press of "scan" does nothing).
    // quiet (0.8.1): the answer of a poll does not ask for a redraw by itself (see drain).
    bool post(const std::string& req, Callback cb = {}, bool quiet = false) {
        const bool slow = is_slow_cmd(req);
        Lane& l = lanes_[slow ? 1 : 0];
        {
            std::lock_guard<std::mutex> lk(l.mu);
            if (slow) {
                std::lock_guard<std::mutex> ik(inflight_mu_);
                if (!inflight_.insert(req).second) return false;
            }
            l.q.push_back(Job{req, std::move(cb), quiet});
        }
        l.cv.notify_one();
        return true;
    }
    // Main thread: run the callbacks of finished calls. Returns true if any that is not quiet ran.
    bool drain() {
        std::deque<Done> d;
        {
            std::lock_guard<std::mutex> lk(done_mu_);
            d.swap(done_);
        }
        bool loud = false;
        for (auto& x : d) {
            if (x.cb) x.cb(x.raw);
            if (!x.quiet) loud = true;
        }
        return loud;
    }
    bool busy() {
        std::lock_guard<std::mutex> lk(inflight_mu_);
        return !inflight_.empty();
    }

private:
    struct Job { std::string req; Callback cb; bool quiet = false; };
    struct Done { Callback cb; std::string raw; bool quiet = false; };
    struct Lane {
        std::mutex mu;
        std::condition_variable cv;
        std::deque<Job> q;
        std::thread th;
        bool stop = false;
        FdSlot fd;
    };
    void run(int idx) {
        Lane& l = lanes_[idx];
        for (;;) {
            Job j;
            {
                std::unique_lock<std::mutex> lk(l.mu);
                l.cv.wait(lk, [&]() { return l.stop || !l.q.empty(); });
                if (l.stop) return;
                j = std::move(l.q.front());
                l.q.pop_front();
            }
            std::string raw = query_unix_socket(sock_.c_str(), j.req, &l.fd);
            {
                std::lock_guard<std::mutex> lk(inflight_mu_);
                inflight_.erase(j.req);
            }
            {
                std::lock_guard<std::mutex> lk(done_mu_);
                done_.push_back(Done{std::move(j.cb), std::move(raw), j.quiet});
            }
            SDL_Event ev;  // wake the main loop, which may be waiting in SDL_WaitEventTimeout
            SDL_zero(ev);
            ev.type = SDL_USEREVENT;
            SDL_PushEvent(&ev);
        }
    }
    std::string sock_;
    Lane lanes_[2];
    std::set<std::string> inflight_;  // slow requests queued or running
    std::mutex inflight_mu_;
    std::mutex done_mu_;
    std::deque<Done> done_;
};

DaemonAsync g_async;

// Ask for a fresh status in the background and hand it to the callback on the main thread.
void post_status(const std::function<void(aegis::DaemonStatus&&)>& cb) {
    const long long since = games_since_rev();
    g_async.post(status_request(since), [cb, since](const std::string& raw) {
        cb(raw.empty() ? status_fallback() : status_from_raw(raw, since));
    });
}

bool query_xrandr_current(int* out_w, int* out_h) {
    FILE* fp = ::popen("/usr/local/bin/xrandr --query 2>/dev/null", "r");
    if (!fp) fp = ::popen("xrandr --query 2>/dev/null", "r");
    if (!fp) return false;
    char line[512];
    bool ok = false;
    while (std::fgets(line, sizeof(line), fp)) {
        const char* p = std::strstr(line, "current ");
        if (!p) continue;
        int w = 0, h = 0;
        if (std::sscanf(p, "current %d x %d", &w, &h) == 2 && w >= 640 && h >= 480) {
            *out_w = w;
            *out_h = h;
            ok = true;
            break;
        }
    }
    ::pclose(fp);
    return ok;
}

// 0.8.5: read `xrandr --query` whole. Empty when there is no X or no xrandr.
std::string read_xrandr_text() {
    FILE* fp = ::popen("/usr/local/bin/xrandr --query 2>/dev/null || xrandr --query 2>/dev/null", "r");
    if (!fp) return "";
    std::string out;
    char buf[1024];
    while (std::fgets(buf, sizeof(buf), fp)) out += buf;
    ::pclose(fp);
    return out;
}

// 0.8.5: where the TV window goes = the mode the panel really shows. When the X screen is bigger than that mode
// (virtual size, panning, a leftover mode) it is shrunk to the panel first, so nothing falls outside the picture.
aegis::dfit::Fit fit_display(aegis::dfit::XrInfo* info_out, bool allow_fix) {
    aegis::dfit::XrInfo info = aegis::dfit::parse_xrandr(read_xrandr_text());
    aegis::dfit::Fit f = aegis::dfit::choose_fit(info);
    if (allow_fix && f.need_fix && !f.fix_args.empty()) {
        const std::string cmd = "(/usr/local/bin/xrandr " + f.fix_args + "|| xrandr " + f.fix_args + ") >/tmp/xrandr_fit.log 2>&1";
        if (std::system(cmd.c_str()) != 0) std::fprintf(stderr, "aegis-ui: xrandr fix failed: %s\n", f.fix_args.c_str());
        info = aegis::dfit::parse_xrandr(read_xrandr_text());
        f = aegis::dfit::choose_fit(info);
    }
    if (info_out) *info_out = info;
    return f;
}

std::string json_escape(const std::string& s) {
    std::string out;
    out.reserve(s.size());
    for (char c : s) {
        if (c == '"' || c == '\\') out.push_back('\\');
        out.push_back(c);
    }
    return out;
}

// 0.8.1: extra fields for the QEMU cases (install row, cursor, power key question, Apagando screen).
struct UiExtra { bool install_hidden = false, cursor_vis = false, power_ask = false, shutting = false; int settings_idx = 0; bool choice_open = false; int choice_idx = 0, choice_count = 0, set_cat = 0; };

void write_ui_status(int w, int h, const char* driver, ScreenMode mode, ModalKind modal, const aegis::DaemonStatus& st,
                     const UiExtra& x = UiExtra{}) {
    std::ofstream out(kUiStatusFile);
    if (!out) return;
    const char* mode_s = "streaming";
    if (mode == ScreenMode::ARCADE_WHEEL) mode_s = "arcade_wheel";
    else if (mode == ScreenMode::ARCADE_GAMES) mode_s = "arcade_games";
    else if (mode == ScreenMode::ALL_APPS) mode_s = "all_apps";
    out << "{\n"
        << "  \"width\": " << w << ",\n"
        << "  \"height\": " << h << ",\n"
        << "  \"renderer\": \"" << (driver ? driver : "?") << "\",\n"
        << "  \"mode\": \"" << mode_s << "\",\n"
        << "  \"modal\": " << int(modal) << ",\n"
        << "  \"daemon_connected\": " << (st.connected ? "true" : "false") << ",\n"
        << "  \"uinput_ok\": " << (st.uinput_ok ? "true" : "false") << ",\n"
        << "  \"pin\": \"" << st.pin << "\",\n"
        << "  \"ip\": \"" << st.ip << "\",\n"
        << "  \"connected_count\": " << st.connected_count << ",\n"
        << "  \"games_count\": " << st.games.size() << ",\n"
        << "  \"apps_count\": " << st.apps.size() << ",\n"
        << "  \"arcade_active\": " << (st.arcade_active ? "true" : "false") << ",\n"
        << "  \"app_active\": " << (st.app_active ? "true" : "false") << ",\n"
        << "  \"boots\": " << st.boots << ",\n"
        << "  \"restored\": " << (st.restored ? "true" : "false") << ",\n"
        << "  \"version\": \"" << st.version << "\",\n"
        << "  \"install_row_hidden\": " << (x.install_hidden ? "true" : "false") << ",\n"
        << "  \"cursor_visible\": " << (x.cursor_vis ? "true" : "false") << ",\n"
        << "  \"power_ask\": " << (x.power_ask ? "true" : "false") << ",\n"
        << "  \"shutting\": " << (x.shutting ? "true" : "false") << ",\n"
        << "  \"settings_idx\": " << x.settings_idx << ",\n"
        << "  \"set_cat\": " << x.set_cat << ",\n"
        << "  \"choice_open\": " << (x.choice_open ? "true" : "false") << ",\n"
        << "  \"choice_idx\": " << x.choice_idx << ",\n"
        << "  \"choice_count\": " << x.choice_count << ",\n"
        << "  \"phase\": " << st.phase << "\n"
        << "}\n";
}

// 0.9.0 R2 (TV-2): game list order and filter (A#12), the virtual rows above the consoles (A#10) and the search in all consoles (A#14).
aegis::glist::Order g_order = aegis::glist::Order::DEFAULT;
aegis::glist::Filter g_filter = aegis::glist::Filter::ALL;
const std::vector<aegis::RecentItem>* g_recents_ptr = nullptr;  // points at st.recents (st lives as long as main)
constexpr const char* kSearchKey = "__search";                    // virtual console: the query is searched in ALL consoles
std::vector<std::string> g_search_hist;                           // last 5 searches, newest first

std::string aegis_file(const char* name) {
    const char* home = std::getenv("HOME");
    return home ? std::string(home) + "/.aegis/" + name : std::string();
}

// A#13 / A#1: the logic lives in gameview.hpp (tested in tests/test_gameview.cpp).
std::vector<aegis::SystemItem> build_systems(const aegis::DaemonStatus& s) {
    auto v = aegis::build_systems_list(s.games, s.recents);
    std::vector<aegis::SystemItem> head;
    head.push_back(aegis::SystemItem{kSearchKey, "Buscar en todas las consolas", "Todas las consolas", 0});
    for (const auto& r : aegis::hub::virtual_rows(s.recents, s.games)) head.push_back(aegis::SystemItem{r.key, r.label, "", r.count});
    v.insert(v.begin(), head.begin(), head.end());
    return v;
}

// A#1: one cached index list; the 4 callers keep the same call and get a view, not a copy of 9,100 games.
aegis::GameListCache g_game_list_cache;
// R2: the same call also gives the virtual rows, the order and the filter. Plain lists (order and filter off) come straight
// from the cache; the other ones are built once and kept until the list, the console, the query or the order change.
aegis::GameView games_for_system(const std::vector<aegis::ArcadeGameItem>& all, const std::string& sys, const std::string& query = "") {
    static std::string c_sys, c_q, c_recents;
    static aegis::glist::Order c_order = aegis::glist::Order::DEFAULT;
    static aegis::glist::Filter c_filter = aegis::glist::Filter::ALL;
    static const void* c_first = nullptr;
    static size_t c_n = 0;
    static aegis::GameView c_view;
    const bool virt = aegis::hub::is_virtual(sys);
    static const std::vector<aegis::RecentItem> no_recents;
    const std::vector<aegis::RecentItem>& rec = g_recents_ptr ? *g_recents_ptr : no_recents;
    const bool plain = !virt && g_order == aegis::glist::Order::DEFAULT && g_filter == aegis::glist::Filter::ALL;
    if (plain) return g_game_list_cache.get(all, sys, query);
    std::string rs;
    for (size_t i = 0; i < rec.size() && i < 12; ++i) rs += rec[i].system + ":" + rec[i].file + "|";
    const aegis::GameView base = virt ? aegis::GameView() : g_game_list_cache.get(all, sys, query);
    const void* first = virt ? (all.empty() ? nullptr : static_cast<const void*>(&all[0])) : (base.empty() ? nullptr : static_cast<const void*>(&base[0]));
    const size_t n = virt ? all.size() : base.size();
    // a favourite toggled or a list refresh gives a new array (first / size change); the signature of the games changes with it
    static unsigned long long c_sig = 0;
    unsigned long long sig = 1469598103934665603ULL;
    for (const auto& g : all) sig = (sig ^ (unsigned long long)(g.favorite ? 3 : 1) ^ (g.title.size() << 4) ^ (g.has_cover ? 1ULL << 40 : 0) ^ (g.players_known ? (unsigned long long)g.players << 44 : 0)) * 1099511628211ULL;
    if (sys == c_sys && query == c_q && g_order == c_order && g_filter == c_filter && first == c_first && n == c_n && rs == c_recents && sig == c_sig) return c_view;
    std::vector<aegis::ArcadeGameItem> items;
    if (!virt) {
        for (size_t i = 0; i < base.size(); ++i) items.push_back(base[i]);
    } else if (sys == kSearchKey) {
        items = aegis::search::all_consoles(all, query);
    } else {
        items = aegis::hub::games_of(sys, rec, all);
        if (!query.empty()) {
            const std::string q = aegis::glist::fold(query);
            items.erase(std::remove_if(items.begin(), items.end(), [&](const aegis::ArcadeGameItem& g) { return aegis::glist::fold(g.title).find(q) == std::string::npos; }), items.end());
        }
    }
    // the search keeps its own ranking and "Continuar jugando" is one game: no order for them
    const auto order = (sys == kSearchKey || sys == aegis::hub::kContinue || sys == aegis::hub::kRecents) ? aegis::glist::Order::DEFAULT : g_order;
    items = aegis::glist::apply(items, order, g_filter, rec);
    auto snap = std::make_shared<const std::vector<aegis::ArcadeGameItem>>(std::move(items));
    auto idx = std::make_shared<std::vector<int>>(snap->size());
    for (size_t i = 0; i < idx->size(); ++i) (*idx)[i] = int(i);
    c_view = aegis::GameView(snap, idx);
    c_sys = sys; c_q = query; c_order = g_order; c_filter = g_filter; c_first = first; c_n = n; c_recents = rs; c_sig = sig;
    return c_view;
}
std::string upper_ascii(std::string s) {
    for (char& c : s) c = char(std::toupper(static_cast<unsigned char>(c)));
    return s;
}

std::string friendly_core(const std::string& c) {
    if (c.find("mame2003") != std::string::npos) return "MAME 2003-Plus";
    if (c.find("fbneo") != std::string::npos) return "FBNeo";
    if (c.find("snes9x") != std::string::npos) return "Snes9x";
    return c;
}

}  // namespace

int main(int argc, char** argv) {
    int seconds = 0;
    bool windowed = false;
    const char* sock_path = kDefaultSocket;
    const char* send_json = nullptr;  // --send <json>: one request to the daemon, print the answer, exit (used by the VM tests)
    for (int i = 1; i < argc; ++i) {
        std::string arg = argv[i];
        if (arg == "--send" && i + 1 < argc) {
            send_json = argv[++i];
        } else if (arg == "--seconds" && i + 1 < argc) {
            seconds = std::atoi(argv[++i]);
        } else if (arg == "--windowed") {
            windowed = true;
        } else if (arg == "--socket" && i + 1 < argc) {
            sock_path = argv[++i];
        } else if (arg == "--list-pads") {
            // Used by aegisd before each game: a fresh SDL process numbers the pads the same way RetroArch's sdl2
            // driver will, so "index<TAB>name" tells which pad is which player. No window is opened.
            if (SDL_Init(SDL_INIT_JOYSTICK) != 0) {
                std::fprintf(stderr, "SDL_Init failed: %s\n", SDL_GetError());
                return 1;
            }
            for (int j = 0; j < SDL_NumJoysticks(); ++j) {
                const char* n = SDL_JoystickNameForIndex(j);
                std::string name = n ? n : "";
                for (char& c : name) {
                    if (c == '\t' || c == '\n' || c == '\r') c = ' ';
                }
                // Third column: the SDL GUID (32 hex), so aegisd can keep a mapping / order per pad model.
                char guid_text[40] = {0};
                SDL_JoystickGetGUIDString(SDL_JoystickGetDeviceGUID(j), guid_text, int(sizeof(guid_text)));
                std::printf("%d\t%s\t%s\n", j, name.c_str(), guid_text);
            }
            SDL_Quit();
            return 0;
        }
    }
    if (send_json) {
        std::string out = query_unix_socket(sock_path, send_json);
        std::printf("%s\n", out.c_str());
        return out.empty() ? 1 : 0;
    }

    if (SDL_Init(SDL_INIT_VIDEO | SDL_INIT_JOYSTICK | SDL_INIT_GAMECONTROLLER) != 0) {
        std::fprintf(stderr, "SDL_Init failed: %s\n", SDL_GetError());
        return 1;
    }
    IMG_Init(IMG_INIT_PNG);
    TTF_Init();
    SDL_EnableScreenSaver();  // SDL turns DPMS off by default; the idle screen-off needs it on.

    // Pad database: SDL already knows many pads; this file adds the community list (zlib licence, see
    // assets/gamecontrollerdb.LICENSE.txt). A user file in ~/.aegis/ wins, so a strange pad can be fixed by hand.
    {
        std::string db = find_asset("gamecontrollerdb.txt");
        if (!db.empty()) SDL_GameControllerAddMappingsFromFile(db.c_str());
        if (const char* home = std::getenv("HOME")) {
            std::string user_db = std::string(home) + "/.aegis/gamecontrollerdb.txt";
            if (::access(user_db.c_str(), R_OK) == 0) SDL_GameControllerAddMappingsFromFile(user_db.c_str());
        }
    }
    // A pad SDL has a mapping for is opened as a game controller (same button names on every brand);
    // any other pad is opened as a plain joystick with raw button numbers.
    auto pad_family_of = [](SDL_GameController* gc) -> aegis::PadFamily {
        switch (SDL_GameControllerGetType(gc)) {
            case SDL_CONTROLLER_TYPE_PS3:
            case SDL_CONTROLLER_TYPE_PS4:
            case SDL_CONTROLLER_TYPE_PS5:
                return aegis::PadFamily::PLAYSTATION;
            case SDL_CONTROLLER_TYPE_NINTENDO_SWITCH_PRO:
#if SDL_VERSION_ATLEAST(2, 24, 0)
            case SDL_CONTROLLER_TYPE_NINTENDO_SWITCH_JOYCON_LEFT:
            case SDL_CONTROLLER_TYPE_NINTENDO_SWITCH_JOYCON_RIGHT:
            case SDL_CONTROLLER_TYPE_NINTENDO_SWITCH_JOYCON_PAIR:
#endif
                return aegis::PadFamily::NINTENDO;
            default:
                return aegis::PadFamily::XBOX;
        }
    };
    auto open_pad = [&](int index) -> std::string {
        if (SDL_IsGameController(index)) {
            SDL_GameController* gc = SDL_GameControllerOpen(index);
            if (gc) {
                const char* n = SDL_GameControllerName(gc);
                return n ? n : "mando";
            }
        }
        SDL_Joystick* js = SDL_JoystickOpen(index);
        if (!js) return "";
        const char* n = SDL_JoystickName(js);
        return n ? n : "mando";
    };
    for (int i = 0; i < SDL_NumJoysticks(); ++i) {
        open_pad(i);
    }

    int req_w = 1024, req_h = 768, req_x = 0, req_y = 0;
    aegis::dfit::XrInfo xinfo;
    aegis::dfit::Fit xfit;
    if (!windowed) {
        xfit = fit_display(&xinfo, true);
        if (xfit.ok) {
            req_w = xfit.w; req_h = xfit.h; req_x = xfit.x; req_y = xfit.y;
        } else if (!query_xrandr_current(&req_w, &req_h)) {
            SDL_DisplayMode dm{};
            if (SDL_GetCurrentDisplayMode(0, &dm) == 0 && dm.w >= 640 && dm.h >= 480) {
                req_w = dm.w;
                req_h = dm.h;
            } else {
                req_w = 1280;
                req_h = 720;
            }
        }
    }
    Uint32 win_flags = windowed ? 0 : SDL_WINDOW_BORDERLESS;
    SDL_Window* win = SDL_CreateWindow(
        "Aegis OS",
        windowed ? SDL_WINDOWPOS_UNDEFINED : req_x,
        windowed ? SDL_WINDOWPOS_UNDEFINED : req_y,
        req_w, req_h,
        win_flags
    );
    if (!win) {
        std::fprintf(stderr, "CreateWindow failed: %s\n", SDL_GetError());
        return 2;
    }
    SDL_ShowCursor(SDL_DISABLE);

    SDL_Renderer* ren = SDL_CreateRenderer(win, -1, SDL_RENDERER_ACCELERATED | SDL_RENDERER_PRESENTVSYNC);
    if (!ren) ren = SDL_CreateRenderer(win, -1, SDL_RENDERER_SOFTWARE);

    int width = 0, height = 0;
    SDL_GetRendererOutputSize(ren, &width, &height);
    std::fprintf(stderr, "aegis-ui req=%dx%d output=%dx%d\n", req_w, req_h, width, height);
    // 0.8.5: the picture never goes past the panel. If the renderer is bigger than the mode, cut the window back.
    if (!windowed && xfit.ok && (width != xfit.w || height != xfit.h)) {
        std::fprintf(stderr, "aegis-ui: window %dx%d differs from the panel mode %dx%d, resizing\n", width, height, xfit.w, xfit.h);
        SDL_SetWindowSize(win, xfit.w, xfit.h);
        SDL_SetWindowPosition(win, xfit.x, xfit.y);
        SDL_GetRendererOutputSize(ren, &width, &height);
    }
    {
        int ww = 0, wh = 0;
        SDL_GetWindowSize(win, &ww, &wh);
        std::fprintf(stderr, "%s\n", aegis::dfit::describe(xinfo, xfit, ww, wh, width, height, width, height, 1.0).c_str());
    }
    std::fflush(stderr);
    SDL_RendererInfo rinfo{};
    SDL_GetRendererInfo(ren, &rinfo);
    // 0.8.1 (fix_rendimiento_081.md 3.1): say which renderer runs; with the software one, skip the costly effects
    // (the per-game full-screen backdrop and the top bar fade).
    const bool soft_render = rinfo.name && std::strcmp(rinfo.name, "software") == 0;
    std::fprintf(stderr, "aegis-ui renderer=%s light_fx=%d vsync=%d accelerated=%d max_tex=%dx%d driver_env=%s\n", rinfo.name ? rinfo.name : "?",
                 soft_render ? 1 : 0, (rinfo.flags & SDL_RENDERER_PRESENTVSYNC) ? 1 : 0, (rinfo.flags & SDL_RENDERER_ACCELERATED) ? 1 : 0,
                 rinfo.max_texture_width, rinfo.max_texture_height, std::getenv("SDL_RENDER_DRIVER") ? std::getenv("SDL_RENDER_DRIVER") : "(auto)");
    std::fflush(stderr);

    aegis::DaemonStatus st = fetch_status(sock_path);
    aegis::i18n::set_language(st.lang);
    aegis::ThemePalette pal = aegis::theme_of(st);
    aegis::set_thick_focus(st.access_thick);
    aegis::LayoutMetrics m = aegis::compute_layout(width, height, st.ui_scale_pct, aegis::effective_safe_pct(st.access_safe_pct, st.ui_overscan));
    std::fprintf(stderr, "aegis-ui layout: screen=%dx%d scale=%.2f margin=%d ui_scale_pct=%d safe_pct=%d\n", width, height, m.scale, m.margin,
                 st.ui_scale_pct, aegis::effective_safe_pct(st.access_safe_pct, st.ui_overscan));
    std::fflush(stderr);
    auto font_pt = [&](int base) -> int { return std::max(10, int(base * m.scale + 0.5)); };
    auto px = [&](double v) -> int { return std::max(1, int(v * m.scale + 0.5)); };

    std::string font_reg_path = find_asset("font.ttf");
    std::string font_bold_path = find_asset("font_bold.ttf");
    if (font_bold_path.empty()) font_bold_path = font_reg_path;
    TTF_Font* f_hero = nullptr;
    TTF_Font* f_big = nullptr;
    TTF_Font* f_mid = nullptr;
    TTF_Font* f_small = nullptr;
    TTF_Font* f_tiny = nullptr;

    TextureCache cache;
    cache.ren = ren;
    cache.width = width;
    cache.height = height;

    int cta_w = px(184), cta_h = px(44), dock_w = width - m.margin * 2;
    int car_tile_w = px(112), car_tile_h = px(136);
    int modal_w = std::min(width - m.margin * 2, px(900));
    int modal_h = std::min(height - px(76), px(530));

    SDL_Texture* bg_stream_tex = nullptr;
    SDL_Texture* bg_arcade_tex = nullptr;
    SDL_Texture* pill_red_tex = nullptr;
    SDL_Texture* pill_blue_tex = nullptr;
    SDL_Texture* pill_idle_tex = nullptr;
    SDL_Texture* icon_btn_tex = nullptr;
    SDL_Texture* icon_btn_focus = nullptr;
    SDL_Texture* cta_red_on = nullptr;
    SDL_Texture* cta_red_off = nullptr;
    SDL_Texture* cta_blue_on = nullptr;
    SDL_Texture* cta_blue_off = nullptr;
    SDL_Texture* cta_sec_on = nullptr;
    SDL_Texture* cta_sec_off = nullptr;
    SDL_Texture* dock_panel_tex = nullptr;
    SDL_Texture* tile_idle_tex = nullptr;
    SDL_Texture* tile_red_focus = nullptr;
    SDL_Texture* tile_blue_focus = nullptr;
    SDL_Texture* qr_card_tex = nullptr;
    SDL_Texture* wheel_active_tex = nullptr;
    SDL_Texture* car_idle_tex = nullptr;
    SDL_Texture* car_focus_tex = nullptr;
    SDL_Texture* modal_bg_tex = nullptr;
    SDL_Texture* top_scrim_tex = nullptr;

    std::string loaded_bg_stream = st.bg_streaming;
    std::string loaded_bg_arcade = st.bg_arcade;
    std::string loaded_theme = st.theme_key;
    int loaded_scale_pct = st.ui_scale_pct;
    // Accessibility (wave 5): safe margin, contrast and focus width. A change rebuilds the layout and the textures.
    auto access_key = [](const aegis::DaemonStatus& s) {
        return std::to_string(aegis::effective_safe_pct(s.access_safe_pct, s.ui_overscan)) + (s.access_contrast ? "c" : "n") + (s.access_thick ? "t" : "f");
    };
    std::string loaded_access = access_key(st);

    auto destroy_tex = [](SDL_Texture*& t) {
        if (t) { SDL_DestroyTexture(t); t = nullptr; }
    };
    auto close_font = [](TTF_Font*& f) {
        if (f) { TTF_CloseFont(f); f = nullptr; }
    };

    // Per-console arcade backgrounds. At most 3 are kept (each is a full-screen texture, about 3.7 MB at 720p), and
    // the background only changes once the wheel stays on a console for 300 ms, so fast scrolling on a slow box
    // does not decode an image per step.
    struct SysBg { std::string key; SDL_Texture* tex = nullptr; };
    std::vector<SysBg> sys_bg_cache;
    std::string sys_bg_shown, sys_bg_wanted;
    auto sys_bg_since = std::chrono::steady_clock::now();
    auto clear_sys_bg = [&]() {
        for (auto& e : sys_bg_cache) {
            if (e.tex) SDL_DestroyTexture(e.tex);
        }
        sys_bg_cache.clear();
    };

    auto rebuild_backdrops = [&]() {
        clear_sys_bg();
        destroy_tex(bg_stream_tex);
        destroy_tex(bg_arcade_tex);
        std::string bs = loaded_bg_stream.empty() ? find_asset("bg_streaming.png") : loaded_bg_stream;
        std::string ba = loaded_bg_arcade.empty() ? find_asset("bg_arcade.png") : loaded_bg_arcade;
        bg_stream_tex = aegis::make_backdrop_tex(ren, bs, width, height, pal.primary, pal.bg_top, pal.bg_bot);
        bg_arcade_tex = aegis::make_backdrop_tex(ren, ba, width, height, pal.arcade, pal.bg_top, pal.bg_bot);
    };

    // Background of one console: its own image when the user chose one, else the arcade background tinted with
    // the console color.
    auto system_backdrop = [&](const std::string& sys) -> SDL_Texture* {
        auto ip = st.system_backdrops.find(sys);
        const std::string own = (ip != st.system_backdrops.end()) ? ip->second : "";
        aegis::Color tint = pal.arcade;
        auto ia = st.system_accents.find(sys);
        if (ia != st.system_accents.end()) aegis::parse_theme_hex(ia->second, tint);
        const std::string ck = sys + "|" + own + "|" + std::to_string(st.system_backdrops_rev);
        for (size_t i = 0; i < sys_bg_cache.size(); ++i) {
            if (sys_bg_cache[i].key == ck) {
                if (i != 0) std::rotate(sys_bg_cache.begin(), sys_bg_cache.begin() + long(i), sys_bg_cache.begin() + long(i) + 1);
                return sys_bg_cache[0].tex;
            }
        }
        SDL_Texture* tex = nullptr;
        if (!own.empty()) {
            tex = aegis::make_backdrop_tex(ren, own, width, height, tint, pal.bg_top, pal.bg_bot);
        } else {
            std::string ba = loaded_bg_arcade.empty() ? find_asset("bg_arcade.png") : loaded_bg_arcade;
            tex = aegis::make_backdrop_tex(ren, ba, width, height, tint, pal.bg_top, pal.bg_bot, 0.45);
        }
        if (!tex) return nullptr;
        sys_bg_cache.insert(sys_bg_cache.begin(), SysBg{ck, tex});
        while (sys_bg_cache.size() > 3) {
            if (sys_bg_cache.back().tex) SDL_DestroyTexture(sys_bg_cache.back().tex);
            sys_bg_cache.pop_back();
        }
        return tex;
    };

    auto rebuild_ui_resources = [&](bool fonts_and_metrics) {
        pal = aegis::theme_of(st);
        aegis::set_thick_focus(st.access_thick);
        if (fonts_and_metrics) {
            m = aegis::compute_layout(width, height, st.ui_scale_pct, aegis::effective_safe_pct(st.access_safe_pct, st.ui_overscan));
            close_font(f_hero); close_font(f_big); close_font(f_mid); close_font(f_small); close_font(f_tiny);
            f_hero = !font_bold_path.empty() ? TTF_OpenFont(font_bold_path.c_str(), font_pt(40)) : nullptr;
            f_big = !font_bold_path.empty() ? TTF_OpenFont(font_bold_path.c_str(), font_pt(30)) : nullptr;
            f_mid = !font_bold_path.empty() ? TTF_OpenFont(font_bold_path.c_str(), font_pt(21)) : nullptr;
            f_small = !font_reg_path.empty() ? TTF_OpenFont(font_reg_path.c_str(), font_pt(16)) : nullptr;
            f_tiny = !font_reg_path.empty() ? TTF_OpenFont(font_reg_path.c_str(), font_pt(13)) : nullptr;
        }
        cta_w = px(184); cta_h = px(44); dock_w = width - m.margin * 2;
        car_tile_w = px(112); car_tile_h = px(136);
        modal_w = std::min(width - m.margin * 2, px(900));
        modal_h = std::min(height - px(76), px(530));

        aegis::clear_ui_caches();
        destroy_tex(pill_red_tex); destroy_tex(pill_blue_tex); destroy_tex(pill_idle_tex);
        destroy_tex(icon_btn_tex); destroy_tex(icon_btn_focus);
        destroy_tex(cta_red_on); destroy_tex(cta_red_off);
        destroy_tex(cta_blue_on); destroy_tex(cta_blue_off);
        destroy_tex(cta_sec_on); destroy_tex(cta_sec_off);
        destroy_tex(dock_panel_tex); destroy_tex(tile_idle_tex); destroy_tex(tile_red_focus); destroy_tex(tile_blue_focus);
        destroy_tex(qr_card_tex); destroy_tex(wheel_active_tex);
        destroy_tex(car_idle_tex); destroy_tex(car_focus_tex);
        destroy_tex(modal_bg_tex); destroy_tex(top_scrim_tex);

        pill_red_tex = aegis::make_rounded_box(ren, m.pill_w, m.pill_h, m.pill_h / 2, Color{pal.primary.r, pal.primary.g, pal.primary.b, 238}, Color{248, 250, 252, 220}, 2, true);
        pill_blue_tex = aegis::make_rounded_box(ren, m.pill_w, m.pill_h, m.pill_h / 2, Color{pal.arcade.r, pal.arcade.g, pal.arcade.b, 238}, Color{224, 242, 254, 240}, 2, true);
        pill_idle_tex = aegis::make_rounded_box(ren, m.pill_w, m.pill_h, m.pill_h / 2, pal.pill_bg, pal.border, 1, false);
        icon_btn_tex = aegis::make_rounded_box(ren, m.pill_h, m.pill_h, m.pill_h / 2, pal.pill_bg, pal.border, 1, true);
        icon_btn_focus = aegis::make_rounded_box(ren, m.pill_h, m.pill_h, m.pill_h / 2, Color{42, 48, 59, 242}, aegis::TEXT, 2, true);

        cta_red_on = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, pal.primary, aegis::TEXT, 2, true);
        cta_red_off = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, Color{Uint8(pal.primary.r * 3 / 4), Uint8(pal.primary.g * 3 / 4), Uint8(pal.primary.b * 3 / 4), 220}, pal.primary, 1, true);
        cta_blue_on = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, pal.arcade, aegis::TEXT, 2, true);
        cta_blue_off = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, Color{Uint8(pal.arcade.r * 3 / 4), Uint8(pal.arcade.g * 3 / 4), Uint8(pal.arcade.b * 3 / 4), 225}, pal.arcade, 1, true);
        cta_sec_on = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, Color{42, 48, 59, 235}, aegis::TEXT, 2, true);
        cta_sec_off = aegis::make_rounded_box(ren, cta_w, cta_h, cta_h / 2, pal.pill_bg, pal.border, 1, true);

        dock_panel_tex = aegis::make_rounded_box(ren, dock_w, m.dock_h, m.radius, pal.panel_bg, pal.border, 1, true);
        tile_idle_tex = aegis::make_rounded_box(ren, m.dock_tile_w, m.dock_tile_h, px(14), pal.card_bg, pal.border, 1, true);
        tile_red_focus = aegis::make_rounded_box(ren, m.dock_tile_w, m.dock_tile_h, px(14), Color{34, 26, 36, 245}, pal.primary, 2, true);
        tile_blue_focus = aegis::make_rounded_box(ren, m.dock_tile_w, m.dock_tile_h, px(14), Color{42, 48, 59, 245}, pal.arcade, 2, true);
        qr_card_tex = aegis::make_rounded_box(ren, m.qr_card_w, m.qr_card_h, m.radius, pal.card_bg, pal.border, 1, true);
        wheel_active_tex = aegis::make_rounded_box(ren, m.wheel_w - px(16), m.wheel_row_h, px(16), Color{42, 48, 59, 235}, pal.arcade, 2, true);

        car_idle_tex = aegis::make_rounded_box(ren, car_tile_w, car_tile_h, px(12), pal.card_bg, pal.border, 1, false);
        car_focus_tex = aegis::make_rounded_box(ren, car_tile_w, car_tile_h, px(12), Color{42, 48, 59, 242}, pal.arcade, 2, true);

        modal_bg_tex = aegis::make_rounded_box(ren, modal_w, modal_h, px(20), Color{pal.bg_top.r, pal.bg_top.g, pal.bg_top.b, 253}, pal.border, 2, true);
        top_scrim_tex = aegis::make_top_scrim_tex(ren, m.top_y + m.pill_h + px(18));
        rebuild_backdrops();
    };
    rebuild_ui_resources(true);

    SDL_Texture* logo_tex = cache.get_image(find_asset("logo.png"));
    int logo_w = 0;
    if (logo_tex) {
        int lw = 1, lh = 1;
        SDL_QueryTexture(logo_tex, nullptr, nullptr, &lw, &lh);
        logo_w = std::max(1, int(double(lw) * (double(m.logo_h) / std::max(1, lh))));
    }
    g_recents_ptr = &st.recents;
    g_search_hist = aegis::search::load(aegis_file("ui_search.txt"));
    std::vector<aegis::SystemItem> systems = build_systems(st);

    // 0.9.0 (A#11): the TV opens on the section used last (Streaming or Arcade).
    ScreenMode mode = aegis::hub::load_section(aegis_file("ui_home.txt")) == "arcade" ? ScreenMode::ARCADE_WHEEL : ScreenMode::STREAMING;
    ModalKind modal = (!st.setup_done && st.connected) ? ModalKind::SETUP_WIZARD : ModalKind::NONE;
    int top_focus = -1;     // -1: body focused, 0: Streaming, 1: Arcade, 2: Apps, 3: Settings
    int stream_focus = 0;   // 0: Primary CTA, 1: Todas Apps, 2: App Dock, 3: Continuar jugando (0.9.0 R3)
    int strip_idx = 0;      // tile of the Continuar jugando strip that has the focus
    int home_strip_n = 0;   // tiles drawn in the last frame (0 = no strip: no recent game, or no room)
    std::vector<aegis::ArcadeGameItem> home_strip_games;  // the games of those tiles, newest first
    int dock_idx = 0;
    int dock_scroll = 0;
    // 0.9.0 (A#10): the wheel starts on "Continuar jugando" (or Recientes / Favoritos) when there is one, else on the first console.
    int wheel_idx = (systems.size() > 1 && aegis::hub::is_virtual(systems[1].key)) ? 1
                    : std::max(0, std::min(int(systems.size()) - 1, aegis::find_system_index(systems, "all") + 1));
    // A#13: the wheel can reorder or lose consoles when the list changes; stay on the same console by key.
    auto rebuild_systems = [&]() {
        std::string keep = (wheel_idx >= 0 && wheel_idx < int(systems.size())) ? systems[wheel_idx].key : std::string();
        systems = build_systems(st);
        int at = keep.empty() ? -1 : aegis::find_system_index(systems, keep);
        wheel_idx = at >= 0 ? at : std::min(std::max(wheel_idx, 0), int(systems.size()) - 1);
        if (wheel_idx < 0) wheel_idx = 0;
    };
    rebuild_systems();
    int wheel_btn = 0;      // 0: wheel, 1: Explorar CTA, 2: Gestor Web
    int game_idx = 0;
    int game_scroll = 0;
    int game_focus = 0;     // 0: Jugar, 1: Favorito, 2: Gestor, 3: Carousel, 4: Back
    int all_apps_idx = 0;
    int set_cat = 0;        // 0:Personalizacion, 1:Pantalla/Cursor, 2:Red/Audio, 3:Arcade, 4:Sistema
    int set_focus = 0;      // 0: categorias izquierda, 1: opciones derecha
    int settings_idx = 0;
    bool confirm_reboot = false;
    bool confirm_forget = false;   // "Olvidar celulares" waits for a second press
    bool confirm_poweroff = false;
    std::vector<aegis::ExplorerVolItem> exp_vols;
    std::vector<aegis::ExplorerEntryItem> exp_entries;
    std::string exp_path;
    std::string exp_summary;
    int exp_vol_idx = 0;
    int exp_dest_idx = 0;
    int exp_focus = 0;      // 0: discos izq, 1: archivos der, 2: btn destino, 3: btn importar carpeta
    int exp_row = 0;
    float anim_modal_t = 0.0f;
    float anim_dock_scroll = 0.0f;
    float anim_wheel_slide = 0.0f;
    int custom_idx = 0;
    constexpr int kCustFixed = 8;  // fixed rows of the apps list (0.9.0 R3: 3 new ones); the apps start after them
    int cust_stage = 0;     // 0: list, 1: URL/pkg input, 2: Name input
    int cust_mode = 0;      // 0: web app, 1: native/tcz/AppImage, 2: manifest JSON URL, 3: Jellyfin address, 4: Plex address
    std::string cust_url = "https://";
    std::string cust_name;
    int hw_tab = 0;         // 0: Wi-Fi, 1: Bluetooth, 2: Audio y GPU
    int hw_idx = -1;        // -1: tabs, >=0: item row
    bool hw_wifi_prompt = false;
    std::string hw_wifi_ssid;
    std::string hw_wifi_psk;
    int install_idx = 0;
    bool install_confirm = false;
    int quick_idx = 0;      // 0..N
    aegis::padui::Ctl pads_ui;         // PADS modal (padlogic.hpp)
    long long pads_last_tick = -1;
    aegis::backupui::Ctl backup_ui;    // BACKUP modal (backuplogic.hpp): backup, restore, safe mode
aegis::updateui::Ctl update_ui;    // UPDATE modal (updatelogic.hpp): update the system, go back
long long update_last_tick = -1;
long long adv_last_tick = -1;
bool ua_notified = false;           // 0.9.1: the "Hay una version nueva" notice was shown (once per boot)
bool update_dismissed = false;     // the "update failed" notice was closed: do not open it again by itself
    // Wave 7: the list screens (one object each for the whole run: a late answer of the daemon never meets a deleted page).
    aegis::advui::GamePrefsPage adv_game;  // settings of a game, a console or all games
    aegis::advui::RemapPage adv_remap;     // buttons of a game, a console or all games
    aegis::advui::PowerPage adv_power;     // energy
    aegis::advui::NetPage adv_net;         // network, saved networks, Bluetooth forget
    aegis::advui::SoundPage adv_sound;     // mute and test
    aegis::audioin::Ctl mic_ctl;           // 0.9.1: sound input (microphone) rows of Ajustes > Sonido
    aegis::audioin::MicTestPage adv_mic;   // 0.9.1: Probar microfono (3 s, nothing is saved)
    aegis::advui::SystemPage adv_sys;      // about, storage, logs, reset
    aegis::advui::DriversPage adv_drivers; // 0.8.3: Sistema > Drivers (detect, install over the internet)
    aegis::advui::Page* adv_page = nullptr;
    ModalKind adv_return = ModalKind::SETTINGS;  // where Back goes (the game card when the page came from it)
    aegis::advui::Countdown power_cd;      // "the PC turns off in 60 s"
    aegis::advui::TimeCtl time_ctl;        // Settings > Hora e idioma
    aegis::advui::InstallRow install_row;  // 0.8.1: hides Sistema > Instalar en Disco Interno on an installed system
    bool install_row_loaded = false;
    int pk_drawn = 0;                      // what the power key question / install row showed at the last redraw
    long long install_row_at = 0;
    aegis::advui::PowerKeyCtl power_key;   // 0.8.1: "Apagar el equipo?" after the power key (aegisd power_key)
    aegis::advui::ShutScreen shut_scr;     // 0.8.1: fixed "Apagando..." / "Reiniciando..." screen
    aegis::keymap::Ask key_ask = aegis::keymap::Ask::NONE;  // question opened by a key (power key, Alt+F4)
    bool time_loaded = false;
    long long time_load_at = 0;
    auto power_busy_ts = std::chrono::steady_clock::now();  // last moment a game / app / long job was running
    bool hw_hidden = false;                // the Wi-Fi prompt is for a hidden network
    int hw_hidden_stage = 0;               // 1: typing the network name, 2: typing the key
    long long backup_last_tick = -1;
    bool safe_dismissed = false;       // the user chose "stay in safe mode": do not open the screen again by itself
    std::string bt_pending;            // Bluetooth code the TV shows while a slow scan / connect runs
    bool win_hidden = false;
    bool osk_open = false;
    int osk_row = 1;
    int osk_col = 0;
    bool rom_search_active = false;
    std::string rom_search;
    bool ctx_is_game = false;
    int ctx_idx = 0;
    bool ctx_confirm_del = false;
    std::string ctx_sys, ctx_file, ctx_title, ctx_core, ctx_rom_path, ctx_app_id, ctx_app_name;
    bool ctx_app_custom = false, ctx_app_hidden = false;
    int wiz_step = 0;
    bool wiz_confirm_skip = false;  // L-4: Back on step 1 asks once before leaving the guide
    bool wiz_seen_daemon = st.connected;  // L-5: the guide opens when the daemon first answers
    int wiz_btn = 0;
    bool wiz_return = false;
    int padw_step = 0;                // PAD_WIZARD: 0 accept, 1 back, 2 mode, 3 menu
    auto padw_until = std::chrono::steady_clock::now();  // the wizard closes itself 20 s after the last press
    aegis::StickNav stick;            // left stick used as menu arrows
    auto last_input_ts = std::chrono::steady_clock::now();  // idle clock for "turn the screen off"
    bool screen_blank = false;
    bool pad_in_use = false;          // last input came from a pad: the bottom bar shows pad button names
    bool mouse_last = false;          // 0.9.0 (A#8): the last input was the mouse (the bar shows nothing); a key or a pad clears it
    bool kbd_seen = false;            // a key was pressed at least once (before that, a pad plugged in decides the bar)
    aegis::osk::Board osk_board;      // 0.9.0 (A#9): page (letters / symbols / accents) and capitals of the on-screen keyboard
    int fit_pct = 0;                  // 0.9.0 (A#7): the value being tried on the "Ajustar a la pantalla" test screen
    bool fit_from_wizard = false;     // the test screen was opened by the first-start guide: it goes back there
    bool fit_asked_first = false;     // the first start already opened the test screen once
    int hist_pick = 0;                // 0.9.0 (A#14): which of the last 5 searches the Enter key loads
    bool trig_l_armed = true, trig_r_armed = true;  // L2 / R2 pulled: one letter jump per pull
    aegis::PadFamily active_family = aegis::PadFamily::GENERIC;
    int pend_btn = 0;                 // PENDING modal: 0 accept, 1 reject, 2 decide later
    std::string pend_dismissed_id;    // request the user chose to decide later: do not reopen it by itself
    aegis::DisplayState disp;         // last answer of the display_* commands
    int disp_btn = 0;                 // DISPLAY_CONFIRM modal: 0 keep, 1 go back
    auto disp_poll_at = std::chrono::steady_clock::now();
    std::string toast_msg;
    auto toast_until = std::chrono::steady_clock::now();
    // Launch-failure panel (arcade.launch_error): title + message for a few seconds, once per seq.
    long long launch_seen_seq = 0;
    bool launch_seq_inited = false;
    std::string launch_panel_title, launch_panel_msg, launch_panel_todo;
    auto launch_panel_until = std::chrono::steady_clock::now();
    bool launch_panel_was_vis = false;
    long long app_err_seen_seq = 0;      // app_launch_error.seq already handled (wave 6)
    bool app_err_inited = false;
    std::string notice_retry_app;        // 0.9.0 R3: app to relaunch while the notice (app_closed) is on screen; empty = no Reintentar

    auto start_ts = std::chrono::steady_clock::now();
    int last_minute = -1;
    bool child_cleared = false;
    bool dirty = true;
    // Wave 4b: proof that the screen is really drawn. After 10 frames /tmp/aegis_ui_ok is touched once a second; the
    // daemon only confirms a new system version while the file is fresh. A stale file from an earlier run is removed.
    int ui_frames = 0;
    auto ui_ok_at = std::chrono::steady_clock::now() - std::chrono::hours(1);
    std::remove("/tmp/aegis_ui_ok");
    bool running = true;

    int cursor_x = width / 2;
    int cursor_y = height / 2;
    bool cursor_down = false;
    bool cursor_ever_moved = false;
    bool cursor_was_vis = false;
    aegis::padnav::CursorRule cur_rule;   // 0.9.0 R4: a navigation press hides the cursor, a real mouse move shows it
    aegis::padnav::Repeater dpad_rep;     // 0.9.0 R4: d-pad buttons and hats repeat while held
    bool toast_was_vis = false;
    bool pin_banner_vis = false;
    bool pin_banner_was_vis = false;
    bool pin_banner_dismissed = false;
    auto last_cursor_ts = start_ts - std::chrono::seconds(10);

    enum HitKind {
        HZ_NONE = 0,
        HZ_TOP,
        HZ_STREAM_CTA,
        HZ_DOCK,
        HZ_HOME_TILE,
        HZ_CHOICE,
        HZ_WHEEL_BTN,
        HZ_WHEEL_ROW,
        HZ_GAME_BTN,
        HZ_GAME_CARD,
        HZ_ALL_APP,
        HZ_SET_CAT,
        HZ_SETTINGS,
        HZ_INSTALLER,
        HZ_CUSTOM,
        HZ_HW_TAB,
        HZ_HW_ROW,
        HZ_QUICK,
        HZ_PADS,
        HZ_EXP_VOL,
        HZ_EXP_ROW,
        HZ_EXP_DEST,
        HZ_EXP_IMPORT,
        HZ_EXP_SCRAPE,
        HZ_EXP_BIOS,
        HZ_EXP_ASSIGN,
        HZ_CTX_ROW,
        HZ_WIZ_BTN,
        HZ_FIT_BTN,
        HZ_OSK_KEY,
        HZ_OSK_TOGGLE,
        HZ_PEND_BTN,
        HZ_DISP_BTN,
        HZ_BACKUP,
        HZ_UPDATE,
        HZ_ADV,
    };
    struct HitZone {
        SDL_Rect r;
        int kind;
        int a;
    };
    std::vector<HitZone> hit_zones;

    // Background daemon polling thread: avoids blocking 60 FPS render/cursor loop on UNIX socket I/O
    std::mutex bg_mu;
    std::atomic<bool> bg_stop{false};
    std::atomic<bool> bg_child_hint{false};
    std::atomic<bool> bg_install_hint{false};
    aegis::DaemonStatus bg_status;
    bool bg_has_status = false;
    std::vector<aegis::RemoteEventItem> bg_events;
    g_async.start(sock_path);
    std::atomic<bool> bg_remote_hint{false};  // a phone is connected: poll its events quickly (M1)
    std::mutex bg_wake_mu;
    std::condition_variable bg_wake_cv;
    auto wake_main = []() {
        SDL_Event wev;
        SDL_zero(wev);
        wev.type = SDL_USEREVENT;
        SDL_PushEvent(&wev);
    };
    std::thread bg_thread([&]() {
        using clock = std::chrono::steady_clock;
        auto next_ev = clock::now();
        auto next_st = clock::now();
        while (!bg_stop.load()) {
            auto tnow = clock::now();
            bool woke = false;
            if (tnow >= next_ev) {
                // Phone connected: 150 ms. Nobody connected: 400 ms is enough for web-page commands.
                next_ev = tnow + std::chrono::milliseconds(bg_remote_hint.load() ? 150 : 400);
                std::string ev_raw = query_unix_socket(sock_path, R"({"cmd":"events"})");
                auto evs = aegis::parse_events(ev_raw);
                if (!evs.empty()) {
                    std::lock_guard<std::mutex> lk(bg_mu);
                    bg_events.insert(bg_events.end(), evs.begin(), evs.end());
                    woke = true;
                }
            }
            tnow = clock::now();
            if (tnow >= next_st) {
                int st_ms = bg_install_hint.load() ? 450 : (bg_child_hint.load() ? 1600 : 1000);
                next_st = tnow + std::chrono::milliseconds(st_ms);
                aegis::DaemonStatus ns = fetch_status(sock_path);
                std::lock_guard<std::mutex> lk(bg_mu);
                bg_status = std::move(ns);
                bg_has_status = true;
                woke = true;
            }
            if (woke) wake_main();
            // Sleep until the next due request (not a fixed 50 ms tick); stop wakes us at once.
            std::unique_lock<std::mutex> wl(bg_wake_mu);
            bg_wake_cv.wait_until(wl, std::min(next_ev, next_st), [&]() { return bg_stop.load(); });
        }
    });

    auto set_toast = [&](const std::string& msg) {
        toast_msg = msg;
        toast_until = std::chrono::steady_clock::now() + std::chrono::seconds(3);
    };
    // Message for a background call that can take up to 12 s: stays up until the answer replaces it.
    auto set_busy_toast = [&](const std::string& msg) {
        toast_msg = msg;
        toast_until = std::chrono::steady_clock::now() + std::chrono::seconds(kScanLimitMs / 1000 + 1);
        dirty = true;
    };
    // Ask for a fresh status in the background, adopt it, then run `then` (all on the main thread).
    auto refresh_status_async = [&](std::function<void()> then) {
        post_status([&, then](aegis::DaemonStatus&& ns) {
            if (ns.connected) {
                st = std::move(ns);
                rebuild_systems();
            }
            if (then) then();
            dirty = true;
        });
    };

    write_ui_status(width, height, rinfo.name, mode, modal, st);

    static constexpr int kSettingsCatCount = aegis::smenu::kCats;  // 0.9.0 A#19: 6 categories, 8 rows at most
    // Wave 7 rows: Pantalla +1 (margin of the TV), Conectividad +2 (network, sound), Arcade +2 (settings and buttons of
    // all games), Sistema +2 (energy, information), and the new category 6 "Hora e idioma".

    auto browse_explorer_path = [&](const std::string& p) {
        // A mount can take seconds: ask in the background, show the answer when it arrives (A2).
        set_toast("Leyendo carpeta...");
        g_async.post("{\"cmd\":\"explorer_browse\",\"path\":\"" + json_escape(p) + "\"}", [&](const std::string& raw) {
            exp_entries = aegis::parse_explorer_browse(raw, &exp_path);
            exp_row = 0;
            if (raw.empty()) set_toast("El sistema no responde");
            else if (exp_focus == 0 && !exp_entries.empty()) exp_focus = 1;
            dirty = true;
        });
    };

    auto open_rom_explorer = [&]() {
        exp_summary.clear();
        exp_entries.clear();
        exp_focus = 0;
        modal = ModalKind::ROM_EXPLORER;
        set_toast("Buscando unidades...");
        g_async.post(R"({"cmd":"explorer_volumes"})", [&](const std::string& raw) {
            exp_vols = aegis::parse_explorer_volumes(raw);
            exp_dest_idx = 0;
            exp_vol_idx = 0;
            for (int i = 0; i < int(exp_vols.size()); ++i) {
                if (!exp_vols[i].is_primary) { exp_vol_idx = i; break; }
            }
            std::string start_p = (!exp_vols.empty()) ? exp_vols[exp_vol_idx].mount_point : "";
            browse_explorer_path(start_p);
            dirty = true;
        });
    };

    auto import_explorer_path = [&](const std::string& src_p) {
        if (src_p.empty() || st.arcade_importing) return;
        std::string tgt = "primary";
        if (exp_dest_idx >= 0 && exp_dest_idx < int(exp_vols.size())) tgt = exp_vols[exp_dest_idx].id;
        set_toast("Importando ROMs / imagen en segundo plano...");
        exp_summary = "Importando en segundo plano (imagenes .img/.img.gz pueden tardar varios minutos)...";
        std::string cmd = "{\"cmd\":\"explorer_import\",\"path\":\"" + json_escape(src_p) + "\",\"target\":\"" + json_escape(tgt) + "\",\"auto_scrape\":true,\"async\":true}";
        g_async.post(cmd);
        st.arcade_importing = true;
        st.arcade_import_done = false;
    };

    auto sync_live_appearance = [&]() {
        if (aegis::i18n::language() != (st.lang == "en" ? "en" : "es")) {
            aegis::i18n::set_language(st.lang);
            dirty = true;
        }
        const bool need_access = (access_key(st) != loaded_access);
        bool need_scale = (st.ui_scale_pct != loaded_scale_pct) || need_access;
        bool need_theme = (st.theme_key != loaded_theme);
        bool need_bg = (st.bg_streaming != loaded_bg_stream || st.bg_arcade != loaded_bg_arcade);
        if (need_scale || need_theme) {
            loaded_access = access_key(st);
            loaded_scale_pct = st.ui_scale_pct;
            loaded_theme = st.theme_key;
            loaded_bg_stream = st.bg_streaming;
            loaded_bg_arcade = st.bg_arcade;
            rebuild_ui_resources(need_scale);
        } else if (need_bg) {
            loaded_bg_stream = st.bg_streaming;
            loaded_bg_arcade = st.bg_arcade;
            rebuild_backdrops();
        }
    };

    auto wallpaper_index = [](const std::string& cur_val) { return cur_val == "solid:black" ? 1 : (cur_val == "solid:gradient" ? 2 : 0); };
    auto set_wallpaper_idx = [&](const std::string& target, int idx) {
        const char* vals[] = {"default", "solid:black", "solid:gradient"};
        const char* names[] = {"Default", "OLED Negro", "Degradado Tema"};
        std::string cmd = "{\"cmd\":\"set_wallpaper_preset\",\"target\":\"" + target + "\",\"preset\":\"" + vals[idx] + "\"}";
        aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, cmd));
        if (ns.connected) st.bg_streaming = ns.bg_streaming, st.bg_arcade = ns.bg_arcade;
        else st = fetch_status(sock_path);
        sync_live_appearance();
        set_toast("Fondo " + target + ": " + names[idx]);
    };
    auto cycle_wallpaper = [&](const std::string& target, const std::string& cur_val, int dir) {
        set_wallpaper_idx(target, (wallpaper_index(cur_val) + dir + 3) % 3);
    };

    auto apply_ui_prefs_cmd = [&](const std::string& json_cmd, const std::string& toast_str) {
        aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, json_cmd));
        if (ns.connected) {
            st.ui_theme = ns.ui_theme;
            st.has_custom_theme = ns.has_custom_theme;
            st.custom_pal = ns.custom_pal;
            st.custom_theme_name = ns.custom_theme_name;
            st.theme_key = ns.theme_key;
            st.show_qr_home = ns.show_qr_home;
            st.show_top_clock = ns.show_top_clock;
            st.show_app_tags = ns.show_app_tags;
            st.ui_scale_pct = ns.ui_scale_pct;
            st.resolution = ns.resolution;
        } else {
            st = fetch_status(sock_path);
        }
        sync_live_appearance();
        set_toast(toast_str);
    };

    // Screens (see internal/hardware/display.go): arrangement and resolution. Every change waits for "keep it?".
    auto refresh_display = [&]() {
        disp = aegis::parse_display(query_unix_socket(sock_path, R"({"cmd":"display_info"})"));
        disp_poll_at = std::chrono::steady_clock::now();
    };
    auto display_change = [&](const std::string& cmd_json, const std::string& done_msg) {
        aegis::DisplayState ns = aegis::parse_display(query_unix_socket(sock_path, cmd_json));
        if (!ns.ok) {
            std::string why = ns.error;
            if (why == "needs_second_display") why = "conecta una segunda pantalla";
            set_toast("Pantalla: " + (why.empty() ? std::string("no se pudo cambiar") : why));
            refresh_display();
            return;
        }
        disp = ns;
        disp_poll_at = std::chrono::steady_clock::now();
        if (disp.pending) {
            disp_btn = 0;
            modal = ModalKind::DISPLAY_CONFIRM;
        }
        set_toast(done_msg);
    };
    auto display_connected_count = [&]() {
        int n = 0;
        for (const auto& o : disp.outputs) {
            if (o.connected) ++n;
        }
        return n;
    };
    auto display_primary_index = [&]() -> int {
        for (size_t i = 0; i < disp.outputs.size(); ++i) {
            if (disp.outputs[i].connected && disp.outputs[i].primary) return int(i);
        }
        for (size_t i = 0; i < disp.outputs.size(); ++i) {
            if (disp.outputs[i].connected) return int(i);
        }
        return -1;
    };
    auto display_layout_name = [](const std::string& l) -> std::string {
        if (l == "primary_only") return "Solo pantalla principal";
        if (l == "duplicate") return "Duplicado";
        if (l == "extend") return "Ampliar";
        if (l == "secondary_only") return "Solo segunda pantalla";
        return "Sin datos";
    };

    // "Pads and players" screen: talks to the daemon with pads_report / pad_* / set_player_order.
    aegis::padui::Env pads_env;
    pads_env.rpc = [&](const std::string& cmd) { return query_unix_socket(sock_path, cmd); };
    pads_env.toast = [&](const std::string& msg) { set_toast(msg); dirty = true; };
    // M-3: pads_report / pad_* / set_player_order go to the slow lane; the answer comes back through drain().
    pads_env.post = [&](const std::string& cmd, std::function<void(const std::string&)> cb) {
        return g_async.post(cmd, [&, cb](const std::string& raw) {
            if (cb) cb(raw);
            dirty = true;
        });
    };
    pads_env.busy_toast = [&](const std::string& msg) { set_busy_toast(msg); };
    auto open_pads_screen = [&]() {
        pads_ui.open(pads_env);
        modal = ModalKind::PADS;
        dirty = true;
    };
    // "Respaldar y restaurar" and the safe-mode screen: every daemon call goes through the background lane.
    aegis::backupui::Env backup_env;
    backup_env.rpc = [&](const std::string& cmd) { return query_unix_socket(sock_path, cmd); };
    backup_env.toast = [&](const std::string& msg) { set_toast(msg); dirty = true; };
    mic_ctl.on_change = [&]() { dirty = true; };  // 0.9.1: an answer of the microphone commands redraws the rows
    backup_env.post = [&](const std::string& cmd, std::function<void(const std::string&)> cb) {
        return g_async.post(cmd, [&, cb](const std::string& raw) {
            if (cb) cb(raw);
            dirty = true;
        });
    };
    backup_env.busy_toast = [&](const std::string& msg) { set_busy_toast(msg); };
    backup_env.clear_toast = [&]() { toast_until = std::chrono::steady_clock::now(); dirty = true; };
    // 0.8.1: the same, but an answer does not redraw the screen. For the polls (power key every 500 ms, sys_about):
    // a full redraw twice a second took a whole CPU core with the software renderer. The caller sets dirty when
    // what it shows changed.
    aegis::backupui::Env quiet_env = backup_env;
    quiet_env.post = [&](const std::string& cmd, std::function<void(const std::string&)> cb) {
        return g_async.post(cmd, [cb](const std::string& raw) {
            if (cb) cb(raw);
        }, true);
    };
    auto open_backup_screen = [&](bool safe_mode) {
        backup_ui.open(backup_env, safe_mode, st.safe_reason);
        modal = ModalKind::BACKUP;
        dirty = true;
    };
    // Wave 7 list screens: every call of a page goes through the background lane (backup_env).
    auto open_adv = [&](aegis::advui::Page* pg, ModalKind back_to = ModalKind::SETTINGS) {
        adv_page = pg;
        adv_return = back_to;
        pg->foc = 0;
        modal = ModalKind::ADV;
        dirty = true;
    };
    // Applies the time zone to the TV itself (localtime) and redraws the clock.
    auto apply_tz = [&]() {
        if (!time_ctl.info.tz_posix.empty()) {
            ::setenv("TZ", time_ctl.info.tz_posix.c_str(), 1);
            ::tzset();
        }
        dirty = true;
    };
    // "Actualizar el sistema": same background lane as the backup screen.
    auto open_update_screen = [&](bool from_failed) {
        update_ui.open(backup_env, from_failed);
        update_ui.set_auto(aegis::isoui::from_status(st));
        modal = ModalKind::UPDATE;
        dirty = true;
    };
    // A raw joystick event (button, hat, axis) for the mapping wizard; it knows which pad sent it by its GUID.
    auto feed_pad_raw = [&](SDL_JoystickID which, aegis::padui::Raw::Kind kind, int index, int value) {
        aegis::padui::Raw r;
        r.kind = kind; r.index = index; r.value = value;
        if (SDL_Joystick* js = SDL_JoystickFromInstanceID(which)) {
            char gt[40] = {0};
            SDL_JoystickGetGUIDString(SDL_JoystickGetGUID(js), gt, int(sizeof(gt)));
            r.guid = gt;
            const char* jn = SDL_JoystickName(js);
            r.name = jn ? jn : "";
        }
        r.ms = std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count();
        pads_ui.on_raw(r, pads_env);
        dirty = true;
    };

    // Pad wizard: the next pressed button becomes the action of the current step.
    static const char* const kPadActions[4] = {"accept", "back", "mode", "menu"};
    auto padw_capture = [&](int button) {
        std::string cmd = std::string("{\"cmd\":\"set_pad_map\",\"action\":\"") + kPadActions[std::clamp(padw_step, 0, 3)] +
                          "\",\"delta\":" + std::to_string(button) + "}";
        aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, cmd));
        if (!ns.connected) {
            set_toast("No se pudo guardar el boton");
            return;
        }
        st.pad_accept = ns.pad_accept; st.pad_back = ns.pad_back;
        st.pad_mode = ns.pad_mode; st.pad_menu = ns.pad_menu; st.pad_custom = ns.pad_custom;
        padw_until = std::chrono::steady_clock::now() + std::chrono::seconds(20);
        if (++padw_step >= 4) {
            padw_step = 0;
            set_toast("Botones del mando guardados");
            modal = ModalKind::SETTINGS;
        }
    };

    // Interface language: Spanish <-> English. The whole screen is redrawn in the new language.
    // Used by Settings and by the first-start guide.
    auto toggle_language = [&]() {
        const std::string next = (st.lang == "en") ? "es" : "en";
        aegis::DaemonStatus ns = aegis::parse_daemon_status(
            query_unix_socket(sock_path, "{\"cmd\":\"set_lang\",\"action\":\"" + next + "\"}"));
        if (ns.connected) {
            st.lang = ns.lang;
            aegis::i18n::set_language(st.lang);
            dirty = true;
            set_toast(st.lang == "en" ? "Language: English" : "Idioma: Espanol");
        }
    };

    // Accessibility (wave 5): the daemon keeps the three choices; the TV adopts the answer and redraws.
    // 0.9.0 (A#7): the test screen of "Ajustar a la pantalla" (fitscreen.hpp). One value, 0 to 15 %, in state.ui_overscan.
    auto fit_open = [&](bool from_wizard) {
        fit_pct = aegis::fit::shown_pct(st.access_safe_pct, st.ui_overscan);
        fit_from_wizard = from_wizard;
        modal = ModalKind::FIT_TEST;
        osk_open = false;
        dirty = true;
    };
    auto fit_close = [&](bool save) {
        if (save) {
            query_unix_socket(sock_path, "{\"cmd\":\"ui_pref_set\",\"key\":\"overscan\",\"value\":" + std::to_string(fit_pct) + "}");
            // the old "Margen seguro" goes to 0 so that the two settings never fight (the TV margin wins when it is above 0)
            if (st.access_safe_pct != 0) query_unix_socket(sock_path, R"({"cmd":"set_access","safe_pct":0})");
            st = fetch_status(sock_path);
            sync_live_appearance();
            set_toast("Pantalla ajustada: " + std::to_string(fit_pct) + "%");
        }
        modal = fit_from_wizard ? ModalKind::SETUP_WIZARD : ModalKind::SETTINGS;
        fit_from_wizard = false;
        dirty = true;
    };

    auto apply_access_cmd = [&](const std::string& json, const std::string& ok_msg) {
        // W5 fix M-3: background lane; the answer is adopted on the main thread.
        g_async.post(json, [&, ok_msg](const std::string& raw) {
            aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
            if (!ns.connected || !ns.access_present) {
                set_toast("No se pudo guardar este ajuste: intenta de nuevo");
            } else {
                st.access_safe_pct = ns.access_safe_pct;
                st.access_contrast = ns.access_contrast;
                st.access_thick = ns.access_thick;
                sync_live_appearance();
                set_toast(ok_msg);
            }
            dirty = true;
        });
    };

    // 0.8.5: the drop-down list of the main settings rows, the wizard and the game menu (pages keep their own in Page::pop).
    aegis::ChoiceList main_pop;
    auto active_choice = [&]() -> aegis::ChoiceList* {
        if (main_pop.open) return &main_pop;
        if (modal == ModalKind::ADV && adv_page && adv_page->pop.open) return &adv_page->pop;
        return nullptr;
    };
    // Opens the list; the pick runs apply(index) and then redraws.
    auto pick_from = [&](const std::string& title, std::vector<std::string> labels, int cur, std::function<void(int)> apply) {
        main_pop.show(title, std::move(labels), cur, [&, apply](int i) { apply(i); dirty = true; });
        dirty = true;
    };
    // 0.9.1: an .iso chosen in the explorer. If it is an AegisOS ISO, ask: update, import as a game, or cancel.
    auto iso_chosen = [&](const std::string& path) {
        set_busy_toast("Mirando el archivo...");
        g_async.post("{\"cmd\":\"update_iso_probe\",\"path\":\"" + json_escape(path) + "\"}", [&, path](const std::string& raw) {
            toast_until = std::chrono::steady_clock::now();
            dirty = true;
            if (!aegis::isoui::parse_probe(raw)) { import_explorer_path(path); return; }
            pick_from("Este archivo es una ISO de AegisOS. Que quieres hacer?",
                      {"Actualizar AegisOS con esta ISO", "Importar como juego", "Cancelar"}, 0, [&, path](int i) {
                          if (i == 0) {
                              update_ui.open(backup_env, false);
                              update_ui.open_iso_file(backup_env, path);
                              modal = ModalKind::UPDATE;
                          } else if (i == 1) {
                              import_explorer_path(path);
                          }
                      });
        });
    };

    // 0.9.1 (boot installer): start the install. wipe=true sends the confirmation phrase that lets aegisd erase a disk that
    // already holds AegisOS; without it aegisd answers "instalacion_existente" and touches nothing.
    auto install_go = [&](const std::string& dev, bool wipe) {
        std::string icmd = "{\"cmd\":\"install_start\",\"device\":\"" + json_escape(dev) + "\",\"copy_arcade\":true" +
                           (wipe ? ",\"confirm_wipe\":\"BORRAR TODO\"" : "") + "}";
        set_busy_toast("Preparando la instalacion...");
        g_async.post(icmd, [&](const std::string& raw) {
            aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
            st.install_active = ns.install_active;
            st.install_percent = ns.install_percent;
            st.install_step = ns.install_step;
            st.install_err = ns.install_err;
            st.install_warning = ns.install_warning;
            std::string why = st.install_err.empty() ? aegis::detail::extract_str(raw, "error", "") : st.install_err;
            toast_until = std::chrono::steady_clock::now();
            set_toast(ns.connected ? "Instalando Aegis OS..." : ("Error: " + aegis::isoui::install_error_text(why)));
            dirty = true;
        });
    };
    // 0.9.1 (boot installer): the chosen disk already has AegisOS. Offer Update (keeps the data) first; wiping needs a second,
    // stronger answer. The scan says if this ISO can update that disk and who signed it.
    auto install_existing = [&](const aegis::InstallDiskItem& dk) {
        const std::string dev = dk.device;
        const std::string title = "Este disco ya tiene AegisOS " + (dk.ex_version.empty() ? std::string("?") : dk.ex_version);
        set_busy_toast("Mirando la ISO...");
        g_async.post(R"({"cmd":"update_iso_scan"})", [&, dev, title](const std::string& raw) {
            toast_until = std::chrono::steady_clock::now();
            const aegis::isoui::Scan sc = aegis::isoui::parse_scan(raw);
            const aegis::isoui::Install* in = sc.find(dev);
            const bool can = sc.present && sc.live && in && in->can_update && sc.iso_sig != "bad_signature";
            std::vector<std::string> labels;
            if (can) labels.push_back("Actualizar (conserva ROMs, BIOS, caratulas, web apps, ajustes y partidas)");
            labels.push_back("Instalar nuevo (BORRA todo el disco)");
            labels.push_back("Cancelar");
            std::string ttl = title;
            if (!can) {
                set_toast(sc.iso_sig == "bad_signature" ? aegis::isoui::error_text("bad_signature")
                                                        : aegis::isoui::reason_text(in ? in->reason : std::string("not_aegis_iso")));
            }
            const bool unsigned_iso = sc.iso_sig == "unsigned";
            pick_from(ttl, labels, 0, [&, dev, can, unsigned_iso](int i) {
                const int k = can ? i : i + 1;  // 0 update, 1 wipe, 2 cancel
                if (k == 0) {
                    if (!unsigned_iso) {
                        update_ui.open(backup_env, false);
                        update_ui.open_iso_install(backup_env, dev, false);
                        modal = ModalKind::UPDATE;
                    } else {
                        pick_from("Esta ISO no esta firmada (version de desarrollo).",
                                  {"No, volver", "Actualizar igual (solo si la hiciste tu)"}, 0, [&, dev](int j) {
                                      if (j != 1) return;
                                      update_ui.open(backup_env, false);
                                      update_ui.open_iso_install(backup_env, dev, true);
                                      modal = ModalKind::UPDATE;
                                  });
                    }
                } else if (k == 1) {
                    pick_from("Esto borra AegisOS y todos los datos del disco.", {"Cancelar", "Borrar todo"}, 0, [&, dev](int j) {
                        if (j == 1) install_go(dev, true);
                    });
                }
            });
        });
    };
    // 0.9.0 A#3/A#4: "Apagar o reiniciar" is a list chosen by id (settingsmenu.hpp), and turning off or restarting
    // the PC asks once more in a second list ("No, volver" is the first and the focused answer).
    auto run_power_choice = [&](const std::string& id) {
        const bool off = (id == "poweroff");
        const auto what = off ? aegis::advui::ShutScreen::What::POWEROFF : aegis::advui::ShutScreen::What::REBOOT;
        shut_scr.start(what, std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count());
        query_unix_socket(sock_path, std::string(R"({"cmd":"power_action","action":")") + id + "\"}");
        set_toast(off ? "Apagando sistema..." : "Reiniciando sistema...");
    };
    auto open_power_menu = [&]() {
        std::vector<std::string> labels;
        for (const auto& pc : aegis::smenu::power_choices()) labels.push_back(pc.label);
        const int last = int(labels.size()) - 1;
        pick_from("Apagar o reiniciar", labels, last, [&](int i) {
            const auto& pc = aegis::smenu::power_choices()[size_t(i)];
            const std::string id = pc.id;
            if (id == "cancel") return;
            if (id == "restart_ui") {
                set_toast("Reiniciando interfaz...");
                query_unix_socket(sock_path, R"({"cmd":"power_action","action":"restart_ui"})");
                return;
            }
            const std::string again = id == "poweroff" ? "Si, apagar el equipo" : "Si, reiniciar el equipo";
            pick_from(id == "poweroff" ? "Seguro que quieres apagar?" : "Seguro que quieres reiniciar?", {"No, volver", again}, 0,
                      [&, id](int j) { if (j == 1) run_power_choice(id); });
        });
        main_pop.idx = 0;
    };

    // 0.8.5: resolution list. The values are the modes the screen really offers (xrandr, via display_info), with
    // "Automatico (recomendado)" first = the panel's own mode. The change keeps the "Conservar?" question.
    // 0.8.6: with several screens the list follows them (reslist.hpp): the lit one, a screen chooser first, or in
    // duplicate only the modes both share (aegisd then sets them on every mirrored screen).
    auto open_modes_of = [&](const aegis::ResPlan& plan, int oi) {
        const aegis::DisplayOutputItem out = disp.outputs[size_t(oi)];
        const bool dup = plan.kind == aegis::ResPlan::Kind::DUPLICATE;
        std::vector<std::string> labels, modes;
        int cur = aegis::mode_list(out, dup ? plan.modes : out.modes, &labels, &modes);
        if (dup) {
            // No "Automatico" row: each screen's own best mode would break the mirror.
            if (plan.modes.empty()) { set_toast("Duplicado: las pantallas no comparten ninguna resolucion"); return; }
            labels.erase(labels.begin());
            modes.erase(modes.begin());
            cur = std::max(0, cur - 1);
            set_toast("Duplicado: misma resolucion en ambas");
        }
        pick_from(aegis::mode_list_title(disp, plan, oi), labels, cur, [&, out, modes, dup](int i) {
            if (!dup && i == 0) {
                if (!dup && !out.preferred.empty() && out.mode != out.preferred) {
                    display_change("{\"cmd\":\"display_set_resolution\",\"device\":\"" + json_escape(out.name) + "\",\"resolution\":\"" + json_escape(out.preferred) + "\"}",
                                   "Resolucion: Automatica (" + out.preferred + ")");
                }
                apply_ui_prefs_cmd(R"({"cmd":"set_ui_prefs","resolution":"auto"})", "Resolucion: Automatica");
            } else {
                display_change("{\"cmd\":\"display_set_resolution\",\"device\":\"" + json_escape(out.name) + "\",\"resolution\":\"" + json_escape(modes[size_t(i)]) + "\"}",
                               "Resolucion " + out.name + ": " + modes[size_t(i)]);
            }
        });
    };
    auto open_resolution_list = [&]() {
        refresh_display();
        const aegis::ResPlan plan = aegis::plan_resolution(disp);
        if (!disp.available || plan.kind == aegis::ResPlan::Kind::NONE) {
            set_toast("No hay resoluciones disponibles");
            return;
        }
        if (plan.kind != aegis::ResPlan::Kind::CHOOSE) {
            open_modes_of(plan, plan.outs[0]);
            return;
        }
        std::vector<std::string> labels;
        int cur = 0;
        for (size_t k = 0; k < plan.outs.size(); ++k) {
            labels.push_back(aegis::screen_choice_label(disp, plan.outs[k]));
            if (disp.outputs[size_t(plan.outs[k])].primary) cur = int(k);
        }
        // The pick always opens the next list (also on the screen in use), so the "only closes" rule does not apply.
        main_pop.show("Elegir pantalla", labels, cur, nullptr);
        main_pop.cur = -1;  // no "*": each row already says its resolution
        main_pop.apply = [&, plan](int k) { open_modes_of(plan, plan.outs[size_t(k)]); dirty = true; };
        dirty = true;
    };

    // 0.8.5: every settings row with 3 or more values opens a list (Enter, or Left/Right). Rows that are a slider
    // (UI size, cursor speed, volume, TV margin) keep Left/Right as a small step and open the list with Enter.
    // Returns true when it took the press. Two-value rows (SI/NO, language) still switch at once.
    auto open_setting_list = [&](int cat, int row, int step_dir, bool is_enter) -> bool {
        const bool by_enter = is_enter && step_dir == 0;
        const bool by_side = step_dir != 0;
        if (cat == 0 && (by_enter || by_side)) {
            if (row == 0) {
                const std::string cname = st.custom_theme_name.empty() ? std::string("Personalizado") : st.custom_theme_name;
                const std::vector<std::string> ths{"aegis", "emerald", "amber", "mono", "custom"};
                std::vector<std::string> names{"Aegis Classic", "Esmeralda", "Ambar Pro", "Mono Grafito", cname};
                const int tcount = st.has_custom_theme ? 5 : 4;
                names.resize(size_t(tcount));
                int cur = 0;
                for (int i = 0; i < tcount; ++i) if (st.ui_theme == ths[size_t(i)]) { cur = i; break; }
                pick_from("Tema", names, cur, [&, ths, names](int i) {
                    apply_ui_prefs_cmd("{\"cmd\":\"set_ui_prefs\",\"theme\":\"" + ths[size_t(i)] + "\"}", "Tema: " + names[size_t(i)]);
                });
                return true;
            }
            if (row == 1 || row == 2) {
                const std::string target = row == 1 ? "streaming" : "arcade";
                pick_from(row == 1 ? "Fondo de Streaming" : "Fondo de Arcade", {"Default", "OLED Negro", "Degradado Tema"},
                          wallpaper_index(row == 1 ? st.bg_streaming : st.bg_arcade), [&, target](int i) { set_wallpaper_idx(target, i); });
                return true;
            }
        }
        if (cat == 0 && row == 6 && by_enter) {
            std::vector<std::string> l;
            int cur = 4;
            for (int v = 80; v <= 130; v += 5) {
                l.push_back(std::to_string(v) + "%" + (v == 100 ? " (normal)" : ""));
                if (v == aegis::next_scale_pct(st.ui_scale_pct, 0)) cur = (v - 80) / 5;
            }
            pick_from("Tamano de la interfaz", l, cur, [&](int i) {
                const int ns = 80 + i * 5;
                apply_ui_prefs_cmd("{\"cmd\":\"set_ui_prefs\",\"ui_scale_pct\":" + std::to_string(ns) + "}", "Escala UI: " + std::to_string(ns) + "%");
            });
            return true;
        }
        if (cat == 1) {
            if (row == 0 && (by_enter || by_side)) {
                static const char* cms[] = {"auto", "always", "hidden"};
                int cur = 0;
                for (int i = 0; i < 3; ++i) if (st.cursor_mode == cms[i]) cur = i;
                pick_from("Cursor virtual", {"Automatico", "Siempre visible", "Oculto"}, cur, [&](int i) {
                    query_unix_socket(sock_path, std::string(R"({"cmd":"set_cursor_prefs","cursor_mode":")") + cms[i] + "\",\"cursor_speed\":" + std::to_string(st.cursor_speed) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Cursor virtual: " + st.cursor_mode);
                });
                return true;
            }
            if (row == 1 && by_enter) {
                pick_from("Velocidad del cursor", {"1x", "2x", "3x", "4x", "5x"}, std::clamp(st.cursor_speed, 1, 5) - 1, [&](int i) {
                    query_unix_socket(sock_path, "{\"cmd\":\"set_cursor_prefs\",\"cursor_mode\":\"" + st.cursor_mode + "\",\"cursor_speed\":" + std::to_string(i + 1) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Velocidad del cursor: " + std::to_string(st.cursor_speed) + "x");
                });
                return true;
            }
            if (row == 6 && (by_enter || by_side)) {  // 0.9.0 A#6: one "Resolucion" row, from the screen's real list
                open_resolution_list();
                return true;
            }
            if (row == 4 && (by_enter || by_side)) {
                static const char* oms[] = {"auto", "always", "off"};
                static const char* onames[] = {"Auto", "Siempre visible", "Oculto"};
                int cur = 0;
                for (int i = 0; i < 3; ++i) if (st.osk_mode == oms[i]) cur = i;
                pick_from("Teclado virtual", {onames[0], onames[1], onames[2]}, cur, [&](int i) {
                    apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","osk_mode":")") + oms[i] + "\"}", std::string("Teclado virtual: ") + onames[i]);
                });
                return true;
            }
            if (row == 5 && (by_enter || by_side)) {
                refresh_display();
                if (!disp.available) { set_toast("No se pudo leer las pantallas"); return true; }
                if (display_connected_count() < 2) { set_toast("Conecta una segunda pantalla para cambiar el modo"); return true; }
                static const char* modes[] = {"primary_only", "duplicate", "extend", "secondary_only"};
                int cur = 0;
                std::vector<std::string> l;
                for (int i = 0; i < 4; ++i) { if (disp.layout == modes[i]) cur = i; l.push_back(display_layout_name(modes[i])); }
                pick_from("Pantallas", l, cur, [&](int i) {
                    display_change(std::string(R"({"cmd":"display_set_mode","action":")") + modes[i] + "\"}", "Pantallas: " + display_layout_name(modes[i]));
                });
                return true;
            }
            if (row == 8 && (by_enter || by_side)) {
                static const int kChoices[6] = {0, 5, 10, 15, 30, 60};
                std::vector<std::string> l;
                int cur = 3;
                for (int i = 0; i < 6; ++i) {
                    l.push_back(kChoices[i] == 0 ? std::string("Nunca") : std::to_string(kChoices[i]) + " min");
                    if (kChoices[i] == st.screen_off_min) cur = i;
                }
                pick_from("Apagar pantalla sin actividad", l, cur, [&](int i) {
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(
                        query_unix_socket(sock_path, "{\"cmd\":\"set_screen_off\",\"delta\":" + std::to_string(kChoices[i]) + "}"));
                    if (ns.connected) st.screen_off_min = ns.screen_off_min;
                    set_toast(st.screen_off_min == 0 ? "La pantalla no se apaga sola" : "Pantalla se apaga a los " + std::to_string(st.screen_off_min) + " min sin actividad");
                });
                return true;
            }
            if (row == 9 && by_enter) {
                fit_open(false);  // 0.9.0 (A#7): one setting, with a test screen
                return true;
            }
        }
        if (cat == 2) {
            if (row == 1 && (by_enter || by_side) && st.audio_sinks.size() >= 2) {  // 0.9.1: a list from 2 outputs (was 3)
                std::vector<std::string> l;
                int cur = 0;
                for (size_t i = 0; i < st.audio_sinks.size(); ++i) {
                    l.push_back(st.audio_sinks[i].label.empty() ? st.audio_sinks[i].id : st.audio_sinks[i].label);
                    if (st.audio_sinks[i].is_default) cur = int(i);
                }
                const std::vector<aegis::AudioSinkItem> sinks = st.audio_sinks;
                pick_from("Salida de audio", l, cur, [&, sinks](int i) {
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(
                        query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_select\",\"id\":\"" + json_escape(sinks[size_t(i)].id) + "\"}"));
                    if (ns.connected) st = std::move(ns);
                    set_toast("Audio: " + st.audio_active_label);
                });
                return true;
            }
            if (row == 2 && by_enter) {
                std::vector<std::string> l;
                for (int v = 0; v <= 100; v += 10) l.push_back(std::to_string(v) + "%");
                pick_from("Volumen", l, std::clamp((st.audio_vol_pct + 5) / 10, 0, 10), [&](int i) {
                    query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_volume\",\"percent\":" + std::to_string(i * 10) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Volumen: " + std::to_string(st.audio_vol_pct) + "%");
                });
                return true;
            }
            // 0.9.1: sound input. The list only names the microphones; choosing one never opens it.
            if (row == 7 && (by_enter || by_side)) {
                if (!mic_ctl.info.available) { set_toast("Sin microfono"); mic_ctl.refresh(backup_env); return true; }
                int mcur = 0;
                std::vector<std::string> ml = mic_ctl.labels(&mcur);
                pick_from("Entrada de sonido", ml, mcur, [&](int i) { mic_ctl.choose(backup_env, i); });
                return true;
            }
            if (row == 8 && by_enter) {
                if (!mic_ctl.info.available) { set_toast("Sin microfono"); return true; }
                std::vector<std::string> ml;
                for (int v = 0; v <= 100; v += 10) ml.push_back(std::to_string(v) + "%");
                pick_from("Volumen de entrada", ml, std::clamp((mic_ctl.info.volume_pct + 5) / 10, 0, 10), [&](int i) { mic_ctl.set_volume(backup_env, i * 10); });
                return true;
            }
        }
        if (cat == 5 && row == 0 && (by_enter || by_side)) {
            fit_open(false);  // 0.9.0 (A#7): the old "Margen seguro" is the same setting now
            return true;
        }
        if (cat == 6 && row == 0 && (by_enter || by_side)) {
            if (!time_ctl.info.present || time_ctl.info.zones.empty()) { set_toast("No hay zonas horarias disponibles"); return true; }
            std::vector<std::string> l;
            int cur = 0;
            for (size_t i = 0; i < time_ctl.info.zones.size(); ++i) {
                l.push_back(time_ctl.info.zones[i].label);
                if (time_ctl.info.zones[i].id == time_ctl.info.tz) cur = int(i);
            }
            pick_from("Zona horaria", l, cur, [&](int i) { time_ctl.set_zone(i, backup_env); });
            return true;
        }
        return false;
    };

    auto trigger_setting_row = [&](int cat, int row, int step_dir, bool is_enter) {
        if (open_setting_list(cat, row, step_dir, is_enter)) return;
        confirm_forget = (cat == 4 && row == 1) ? confirm_forget : false;
        confirm_reboot = (cat == 4 && row == 5) ? confirm_reboot : false;
        confirm_poweroff = (cat == 4 && row == 6) ? confirm_poweroff : false;
        if (cat == 0) {
            if (row == 0) {
                // The imported theme is the 5th choice, only when a bundle brought one.
                const std::string cname = st.custom_theme_name.empty() ? std::string("Personalizado") : st.custom_theme_name;
                const char* ths[] = {"aegis", "emerald", "amber", "mono", "custom"};
                const char* tnames[] = {"Aegis Classic", "Esmeralda", "Ambar Pro", "Mono Grafito", cname.c_str()};
                const int tcount = st.has_custom_theme ? 5 : 4;
                int ti = 0;
                for (int i = 0; i < tcount; ++i) if (st.ui_theme == ths[i]) { ti = i; break; }
                ti = (ti + (step_dir != 0 ? step_dir : 1) + tcount) % tcount;
                apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","theme":")") + ths[ti] + "\"}", std::string("Tema: ") + tnames[ti]);
            } else if (row == 1) {
                cycle_wallpaper("streaming", st.bg_streaming, step_dir != 0 ? step_dir : 1);
            } else if (row == 2) {
                cycle_wallpaper("arcade", st.bg_arcade, step_dir != 0 ? step_dir : 1);
            } else if (row == 3) {
                bool nv = !st.show_qr_home;
                apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","show_qr_home":)") + (nv ? "true}" : "false}"), nv ? "QR visible en Inicio" : "QR oculto en Inicio");
            } else if (row == 4) {
                bool nv = !st.show_top_clock;
                apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","show_top_clock":)") + (nv ? "true}" : "false}"), nv ? "Reloj e IP visibles" : "Reloj superior oculto");
            } else if (row == 5) {
                bool nv = !st.show_app_tags;
                apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","show_app_tags":)") + (nv ? "true}" : "false}"), nv ? "Etiquetas de apps visibles" : "Etiquetas de apps ocultas");
            } else if (row == 6) {
                // Left/right: 5 % smaller/bigger. Enter: back to 100 %.
                int ns = (step_dir != 0) ? aegis::next_scale_pct(st.ui_scale_pct, step_dir) : 100;
                if (ns == st.ui_scale_pct && step_dir != 0) {
                    set_toast(ns >= 130 ? "Ya esta en el tamano maximo (130%)" : "Ya esta en el tamano minimo (80%)");
                } else {
                    apply_ui_prefs_cmd("{\"cmd\":\"set_ui_prefs\",\"ui_scale_pct\":" + std::to_string(ns) + "}", "Escala UI: " + std::to_string(ns) + "%");
                }
            } else if (row == 7 && is_enter) {
                custom_idx = 0;
                cust_stage = 0;
                modal = ModalKind::CUSTOMIZE;
            } else if (row == 8) {
                toggle_language();
            }
        } else if (cat == 1) {
            if (row == 0) {
                const char* cms[] = {"auto", "always", "hidden"};
                int ci = 0;
                for (int i = 0; i < 3; ++i) if (st.cursor_mode == cms[i]) { ci = i; break; }
                ci = (ci + (step_dir != 0 ? step_dir : 1) + 3) % 3;
                query_unix_socket(sock_path, std::string(R"({"cmd":"set_cursor_prefs","cursor_mode":")") + cms[ci] + "\",\"cursor_speed\":" + std::to_string(st.cursor_speed) + "}");
                st = fetch_status(sock_path);
                set_toast("Cursor virtual: " + st.cursor_mode);
            } else if (row == 1) {
                int delta = (step_dir != 0) ? step_dir : 1;
                int ns = (step_dir == 0) ? ((st.cursor_speed % 5) + 1) : std::clamp(st.cursor_speed + delta, 1, 5);
                query_unix_socket(sock_path, "{\"cmd\":\"set_cursor_prefs\",\"cursor_mode\":\"" + st.cursor_mode + "\",\"cursor_speed\":" + std::to_string(ns) + "}");
                st = fetch_status(sock_path);
                set_toast("Velocidad del cursor: " + std::to_string(st.cursor_speed) + "x");
            } else if (row == 3 && (is_enter || step_dir != 0)) {
                std::string cmd = st.switch_hdmi_720p ? R"({"cmd":"set_hdmi_720p","enabled":false})" : R"({"cmd":"set_hdmi_720p","enabled":true})";
                st = aegis::parse_daemon_status(query_unix_socket(sock_path, cmd));
                set_toast(st.switch_hdmi_720p ? "HDMI 720p DRM activado" : "HDMI 720p DRM desactivado");
            } else if (row == 4) {
                const char* oms[] = {"auto", "always", "off"};
                const char* onames[] = {"Auto", "Siempre visible", "Oculto"};
                int oi = 0;
                for (int i = 0; i < 3; ++i) if (st.osk_mode == oms[i]) { oi = i; break; }
                oi = (oi + (step_dir != 0 ? step_dir : 1) + 3) % 3;
                apply_ui_prefs_cmd(std::string(R"({"cmd":"set_ui_prefs","osk_mode":")") + oms[oi] + "\"}", std::string("Teclado virtual: ") + onames[oi]);
            } else if (row == 5 && (is_enter || step_dir != 0)) {
                // Arrangement of several screens: main only, duplicate, extend, second only.
                refresh_display();
                if (!disp.available) {
                    set_toast("No se pudo leer las pantallas");
                    return;
                }
                const char* modes[] = {"primary_only", "duplicate", "extend", "secondary_only"};
                int cur = 0;
                for (int i = 0; i < 4; ++i) {
                    if (disp.layout == modes[i]) cur = i;
                }
                int step = (step_dir != 0) ? step_dir : 1;
                int next = cur;
                for (int k = 1; k <= 4; ++k) {
                    int cand = ((cur + step * k) % 4 + 4) % 4;
                    // With one screen only "main screen only" makes sense.
                    if (cand == 0 || display_connected_count() >= 2) { next = cand; break; }
                }
                if (next == cur) {
                    set_toast(display_connected_count() < 2 ? "Conecta una segunda pantalla para cambiar el modo" : "Sin cambios");
                    return;
                }
                display_change(std::string(R"({"cmd":"display_set_mode","action":")") + modes[next] + "\"}",
                               "Pantallas: " + display_layout_name(modes[next]));
            } else if (row == 6 && (is_enter || step_dir != 0)) {
                // Resolution of the main screen, from the list the screen itself offers.
                refresh_display();
                int pi = display_primary_index();
                if (!disp.available || pi < 0 || disp.outputs[pi].modes.empty()) {
                    set_toast("No hay resoluciones disponibles");
                    return;
                }
                const std::vector<std::string> modes = disp.outputs[pi].modes;
                const std::string out_name = disp.outputs[pi].name;
                int n = int(modes.size());
                int cur = 0;
                for (int i = 0; i < n; ++i) {
                    if (modes[i] == disp.outputs[pi].mode) { cur = i; break; }
                }
                int ni = (((cur + (step_dir != 0 ? step_dir : 1)) % n) + n) % n;
                display_change("{\"cmd\":\"display_set_resolution\",\"device\":\"" + json_escape(out_name) + "\",\"resolution\":\"" + json_escape(modes[ni]) + "\"}",
                               "Resolucion " + out_name + ": " + modes[ni]);
            } else if (row == 7) {
                if (step_dir < 0) {
                    // Left puts the default buttons back (right does nothing; Enter opens the wizard).
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, R"({"cmd":"set_pad_map","action":"reset"})"));
                    if (ns.connected) {
                        st.pad_accept = ns.pad_accept; st.pad_back = ns.pad_back;
                        st.pad_mode = ns.pad_mode; st.pad_menu = ns.pad_menu; st.pad_custom = ns.pad_custom;
                    }
                    set_toast("Botones del mando: predeterminados");
                } else if (is_enter) {
                    padw_step = 0;
                    padw_until = std::chrono::steady_clock::now() + std::chrono::seconds(20);
                    modal = ModalKind::PAD_WIZARD;
                }
            } else if (row == 8) {
                // Minutes of no input before the screen turns off, from the list the daemon accepts.
                static const int kChoices[6] = {0, 5, 10, 15, 30, 60};
                int ci = 3;
                for (int i = 0; i < 6; ++i) if (kChoices[i] == st.screen_off_min) { ci = i; break; }
                ci = (ci + (step_dir != 0 ? step_dir : 1) + 6) % 6;
                aegis::DaemonStatus ns = aegis::parse_daemon_status(
                    query_unix_socket(sock_path, "{\"cmd\":\"set_screen_off\",\"delta\":" + std::to_string(kChoices[ci]) + "}"));
                if (ns.connected) st.screen_off_min = ns.screen_off_min;
                set_toast(st.screen_off_min == 0 ? "La pantalla no se apaga sola" : "Pantalla se apaga a los " + std::to_string(st.screen_off_min) + " min sin actividad");
            } else if (row == 9) {
                if (is_enter || step_dir != 0) fit_open(false);  // 0.9.0 (A#7): the test screen replaces the two margins
            }
        } else if (cat == 2) {
            if (row == 0 && is_enter) {
                hw_tab = 0; hw_idx = 0; hw_wifi_prompt = false;
                modal = ModalKind::HARDWARE;
                set_busy_toast("Escaneando...");
                g_async.post(R"({"cmd":"hw_status"})", [&](const std::string& raw) {
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
                    if (ns.connected) {
                        if (!ns.games_present) ns.games = std::move(st.games);  // hw_status may leave the game list out
                        st = std::move(ns);
                    }
                    toast_until = std::chrono::steady_clock::now();
                    dirty = true;
                });
            } else if (row == 1 && (is_enter || step_dir != 0)) {
                if (st.audio_sinks.size() > 1) {
                    int next_i = 0;
                    for (size_t i = 0; i < st.audio_sinks.size(); ++i) {
                        if (st.audio_sinks[i].is_default) { next_i = int((i + 1) % st.audio_sinks.size()); break; }
                    }
                    std::string acmd = "{\"cmd\":\"hw_audio_select\",\"id\":\"" + json_escape(st.audio_sinks[next_i].id) + "\"}";
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, acmd));
                    if (ns.connected) st = std::move(ns);
                    set_toast("Audio: " + st.audio_active_label);
                } else if (is_enter) {
                    hw_tab = 2; hw_idx = 0; modal = ModalKind::HARDWARE;
                }
            } else if (row == 2) {
                int d = (step_dir != 0) ? (step_dir * 10) : 10;
                int nv = (step_dir == 0) ? ((st.audio_vol_pct >= 100) ? 20 : std::min(100, st.audio_vol_pct + 20)) : std::clamp(st.audio_vol_pct + d, 0, 100);
                query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_volume\",\"percent\":" + std::to_string(nv) + "}");
                st = fetch_status(sock_path);
                set_toast("Volumen: " + std::to_string(st.audio_vol_pct) + "%");
            } else if (row == 3 && is_enter) {
                set_busy_toast("Detectando hardware y drivers...");
                g_async.post(R"({"cmd":"hw_autodetect"})", [&](const std::string&) {
                    post_status([&](aegis::DaemonStatus&& ns) {
                        if (ns.connected) st = std::move(ns);
                        set_toast("Hardware analizado: " + st.hw_gpu);
                        dirty = true;
                    });
                });
            } else if (row == 4 && is_enter) {
                open_pads_screen();
            } else if (row == 5 && is_enter) {
                std::vector<aegis::advui::NetPage::Dev> paired;
                for (const auto& d : st.bt_devs) {
                    if (d.paired) paired.push_back({d.mac, d.name});
                }
                adv_net.start(backup_env, paired);
                open_adv(&adv_net);
            } else if (row == 6 && is_enter) {
                adv_sound.start(backup_env, st.audio_muted);
                open_adv(&adv_sound);
            } else if (row == 8 && step_dir != 0) {  // 0.9.1: input volume, 10 points per press
                if (!mic_ctl.info.available) set_toast("Sin microfono");
                else mic_ctl.step_volume(backup_env, step_dir);
            } else if (row == 9 && (is_enter || step_dir != 0)) {  // 0.9.1: mute the microphone
                if (!mic_ctl.info.available) set_toast("Sin microfono");
                else mic_ctl.toggle_mute(backup_env);
            } else if (row == 10 && is_enter) {  // 0.9.1: the owner pressed "Probar microfono": listen 3 s, keep nothing
                if (!mic_ctl.info.available) { set_toast("Sin microfono"); mic_ctl.refresh(backup_env); }
                else { adv_mic.start(backup_env, &mic_ctl); open_adv(&adv_mic); }
            }
        } else if (cat == 3) {
            if (row == 0 && is_enter) {
                open_rom_explorer();
            } else if (row == 1 && (is_enter || step_dir != 0)) {
                std::string cmd = st.limit_retro_fps ? R"({"cmd":"set_limit_retro_fps","enabled":false})" : R"({"cmd":"set_limit_retro_fps","enabled":true})";
                st = aegis::parse_daemon_status(query_unix_socket(sock_path, cmd));
                set_toast(st.limit_retro_fps ? "FPS limitado a velocidad nativa ROM" : "FPS RetroArch sin limite");
            } else if (row == 2 && is_enter) {
                g_async.post(R"({"cmd":"arcade_scrape"})");
                set_toast("Scraper de caratulas iniciado");
            } else if (row == 3 && is_enter) {
                set_busy_toast("Importando desde USB...");
                g_async.post(R"({"cmd":"arcade_usb_import"})", [&](const std::string& raw) {
                    // 0.8.4: the daemon says how many BIOS and ROMs it found and where.
                    const std::string usb_sum = aegis::detail::extract_str(raw, "usb_summary", "");
                    post_status([&, usb_sum](aegis::DaemonStatus&& ns) {
                        if (ns.connected) st = std::move(ns);
                        set_toast((usb_sum.empty() ? std::string() : usb_sum + ". ") + "Juegos indexados: " + std::to_string(st.games.size()));
                        dirty = true;
                    });
                });
            } else if (row == 4 && (is_enter || step_dir != 0)) {
                const bool nv = !st.bg_per_system;
                aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(
                    sock_path, std::string(R"({"cmd":"set_bg_per_system","enabled":)") + (nv ? "true}" : "false}")));
                if (ns.connected) st.bg_per_system = ns.bg_per_system;
                set_toast(st.bg_per_system ? "Cada consola con su fondo" : "Un solo fondo para el arcade");
            } else if (row == 5 && is_enter) {
                open_backup_screen(false);
            } else if (row == 6 && is_enter) {
                open_update_screen(false);
            } else if (row == 7 && is_enter) {
                adv_game.start(backup_env, "", "", "");
                open_adv(&adv_game);
            } else if (row == 8 && is_enter) {
                adv_remap.start(backup_env, "", "", "");
                open_adv(&adv_remap);
            }
        } else if (cat == 6) {
            // Hora e idioma (wave 7C). The daemon keeps the zone and the format (sys_time_*); the TV applies TZ.
            if (row == 0 && (is_enter || step_dir != 0)) {
                time_ctl.step_zone(step_dir != 0 ? step_dir : 1, backup_env);
            } else if (row == 1 && (is_enter || step_dir != 0)) {
                time_ctl.toggle_format(backup_env);
            } else if (row == 2 && is_enter) {
                time_ctl.sync(backup_env);
            } else if (row == 3) {
                toggle_language();
            }
        } else if (cat == 5) {
            // Accessibility: left / right or Enter changes the row; the daemon keeps the choice (set_access).
            if (row == 0) {
                fit_open(false);  // 0.9.0 (A#7)
            } else if (row == 1) {
                const bool nv = !st.access_contrast;
                apply_access_cmd(std::string("{\"cmd\":\"set_access\",\"high_contrast\":") + (nv ? "true}" : "false}"), nv ? "Alto contraste activado" : "Alto contraste apagado");
            } else if (row == 2) {
                const bool nv = !st.access_thick;
                apply_access_cmd(std::string("{\"cmd\":\"set_access\",\"thick_focus\":") + (nv ? "true}" : "false}"), nv ? "Foco grueso activado" : "Foco grueso apagado");
            }
        } else if (cat == 4 && is_enter) {
            if (row == 0) {
                install_idx = 0; install_confirm = false;
                modal = ModalKind::INSTALLER;
                set_busy_toast("Buscando discos...");
                g_async.post(R"({"cmd":"install_disks"})", [&](const std::string& raw) {
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
                    if (ns.connected) {
                        st.install_disks = std::move(ns.install_disks);
                        st.install_boot_dev = ns.install_boot_dev;
                        st.install_active = ns.install_active;
                        st.install_done = ns.install_done;
                        st.install_percent = ns.install_percent;
                        st.install_step = ns.install_step;
                        st.install_err = ns.install_err;
                        st.install_warning = ns.install_warning;
                    }
                    toast_until = std::chrono::steady_clock::now();
                    dirty = true;
                });
            } else if (row == 1) {
                // "Forget phones": a new PIN and every paired phone is cut off. Paired phones keep working until
                // the owner asks for this, so it needs a second press.
                if (!confirm_forget) {
                    confirm_forget = true;
                    set_toast("Pulsa otra vez para olvidar los celulares: tendran que usar el PIN nuevo");
                } else {
                    confirm_forget = false;
                    g_async.post(R"({"cmd":"regen_pin"})", [&](const std::string&) {
                        refresh_status_async([&]() { set_toast("Celulares olvidados. PIN nuevo: " + st.pin); });
                    });
                }
            } else if (row == 2) {
                g_async.post(R"({"cmd":"backup"})");
                set_toast("Guardando configuracion en disco...");
            } else if (row == 3) {
                wiz_step = 0; wiz_btn = 0; wiz_return = false;
                modal = ModalKind::SETUP_WIZARD;
            } else if (row == 4) {
                set_toast("Reiniciando interfaz...");
                query_unix_socket(sock_path, R"({"cmd":"power_action","action":"restart_ui"})");
            } else if (row == 5) {
                open_power_menu();  // 0.9.0 A#3/A#4: one list for turn off / restart; rows 5 and 6 are not rows any more
            } else if (row == 7) {
                // The PIN is optional and off by default: this switch asks for it on the web pages and the phone remote.
                bool nv = !st.require_pin;
                std::string cmd = std::string(R"({"cmd":"set_require_pin","enabled":)") + (nv ? "true}" : "false}");
                aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, cmd));
                if (ns.connected) st.require_pin = ns.require_pin;
                else st = fetch_status(sock_path);
                set_toast(st.require_pin ? "PIN activado: se pide en la web y en el control" : "PIN desactivado");
            } else if (row == 8 && is_enter) {
                // Zip with logs and settings (PINs and Wi-Fi passwords blanked) on the first USB drive.
                set_busy_toast("Guardando diagnostico...");
                g_async.post(R"({"cmd":"diag_export"})", [&](const std::string& raw) {
                    if (aegis::detail::extract_bool(raw, "ok", false)) {
                        std::string f = aegis::detail::extract_str(raw, "export_file", "");
                        size_t sl = f.find_last_of('/');
                        set_toast("Diagnostico guardado: " + (sl == std::string::npos ? f : f.substr(sl + 1)));
                    } else {
                        std::string why = aegis::detail::extract_str(raw, "error", "");
                        set_toast("No se pudo guardar el diagnostico: " + aegis::explain_error(why));
                    }
                    dirty = true;
                });
            } else if (row == 9) {
                adv_power.start(backup_env, st.power_idle_off_min, st.power_profile, st.power_wol);
                open_adv(&adv_power);
            } else if (row == 10) {
                adv_sys.start(backup_env);
                open_adv(&adv_sys);
            } else if (row == 11) {
                adv_drivers.start(backup_env);
                open_adv(&adv_drivers);
            }
        }
    };

    // 0.9.0: the Settings screen speaks in menu coordinates (category, row of settingsmenu.hpp); the handlers above
    // still work on the old ones, so every press goes through this one door.
    auto trigger_menu_row = [&](int c, int i, int step_dir, bool is_enter) {
        const aegis::smenu::Row* mr = aegis::smenu::row_at(c, i);
        if (mr) trigger_setting_row(mr->cat, mr->row, step_dir, is_enter);
    };
    auto menu_row_is_horizontal = [&](int c, int i) {
        const aegis::smenu::Row* mr = aegis::smenu::row_at(c, i);
        return mr && aegis::settings_row_is_horizontal(mr->cat, mr->row);
    };

    auto visible_dock_apps = [&]() {
        std::vector<int> vis;
        for (int i = 0; i < int(st.apps.size()); ++i) {
            if (!st.apps[i].hidden) vis.push_back(i);
        }
        if (vis.empty()) {
            for (int i = 0; i < int(st.apps.size()); ++i) vis.push_back(i);
        }
        return vis;
    };

    // 0.9.0 (A#9): the keys live in osk.hpp (3 pages: letters, symbols and accents; 5 rows each).

    auto active_text_field = [&](std::string** out_buf, size_t* max_len) -> bool {
        if (modal == ModalKind::HARDWARE && hw_wifi_prompt) {
            if (hw_hidden && hw_hidden_stage == 1) { *out_buf = &hw_wifi_ssid; *max_len = 32; return true; }  // wave 7: hidden network name
            *out_buf = &hw_wifi_psk; *max_len = 63; return true;
        }
        if (modal == ModalKind::CUSTOMIZE && cust_stage == 1) { *out_buf = &cust_url; *max_len = 96; return true; }
        if (modal == ModalKind::CUSTOMIZE && cust_stage == 2) { *out_buf = &cust_name; *max_len = 32; return true; }
        if (modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && rom_search_active) { *out_buf = &rom_search; *max_len = 40; return true; }
        return false;
    };

    auto sync_osk_prompt = [&]() {
        osk_open = (st.osk_mode != "off");
        osk_row = 1;
        osk_col = 0;
        osk_board.page = aegis::osk::LETTERS;
    };

    auto open_context_for_current = [&]() -> bool {
        ctx_idx = 0;
        ctx_confirm_del = false;
        if (mode == ScreenMode::ARCADE_GAMES && wheel_idx >= 0 && wheel_idx < int(systems.size())) {
            auto g_list = games_for_system(st.games, systems[wheel_idx].key, rom_search);
            if (!g_list.empty()) {
                int gi = std::clamp(game_idx, 0, int(g_list.size()) - 1);
                const auto& g = g_list[gi];
                ctx_is_game = true;
                ctx_sys = g.system_key;
                ctx_file = g.file_name;
                ctx_title = g.title;
                ctx_core = g.core_name;
                ctx_rom_path = g.rom_path;
                modal = ModalKind::CONTEXT_MENU;
                return true;
            }
        } else if (mode == ScreenMode::STREAMING || mode == ScreenMode::ALL_APPS) {
            int ai = -1;
            if (mode == ScreenMode::ALL_APPS) {
                if (all_apps_idx >= 0 && all_apps_idx < int(st.apps.size())) ai = all_apps_idx;
            } else {
                auto vis = visible_dock_apps();
                if (!vis.empty()) {
                    int di = (stream_focus == 2) ? std::clamp(dock_idx, 0, int(vis.size()) - 1) : 0;
                    ai = vis[di];
                }
            }
            if (ai >= 0 && ai < int(st.apps.size())) {
                ctx_is_game = false;
                ctx_app_id = st.apps[ai].id;
                ctx_app_name = st.apps[ai].name;
                ctx_app_custom = st.apps[ai].custom;
                ctx_app_hidden = st.apps[ai].hidden;
                modal = ModalKind::CONTEXT_MENU;
                return true;
            }
        }
        return false;
    };

    auto complete_setup_wizard = [&]() {
        // W5 fix M-3 / L-5: background lane. If the daemon did not keep it, say so; the guide may come back.
        g_async.post(R"({"cmd":"setup_complete","setup_done":true})", [&](const std::string& raw) {
            if (aegis::detail::extract_bool(raw, "ok", false)) {
                st.setup_done = true;
                refresh_status_async(nullptr);
            } else {
                st.setup_done = false;
                wiz_seen_daemon = false;  // the guide opens again at the next answer
                set_toast("No se pudo guardar la configuracion inicial: la guia saldra otra vez");
            }
            dirty = true;
        });
        st.setup_done = true;  // do not reopen the guide while the daemon answers
        wiz_return = false;
        wiz_confirm_skip = false;
        modal = ModalKind::NONE;
        set_toast("Configuracion inicial lista");
    };

    // Opens a web app or a program. The browser can take seconds to start (HDMI mode switch), so the call goes
    // through the background lane; a refusal comes back as a notice that says what happened and what to do.
    std::string last_app_name;
    auto last_app_launch = std::chrono::steady_clock::now();
    bool app_was_active = false;
    auto launch_app_cmd = [&](const std::string& aid) {
        last_app_name.clear();
        for (const auto& a : st.apps) if (a.id == aid) { last_app_name = a.name; break; }
        last_app_launch = std::chrono::steady_clock::now();
        set_busy_toast("Abriendo la app...");
        g_async.post("{\"cmd\":\"launch_app\",\"id\":\"" + json_escape(aid) + "\"}", [&](const std::string& raw) {
            toast_until = std::chrono::steady_clock::now();
            if (raw.empty()) {
                set_toast("No se pudo abrir la app: " + aegis::explain_app_error(""));
            } else if (!aegis::detail::extract_bool(raw, "ok", false)) {
                set_toast("No se pudo abrir la app: " + aegis::explain_app_error(aegis::detail::extract_str(raw, "error", "")));
            }
            refresh_status_async(nullptr);
            dirty = true;
        });
    };

    // The "Agregar apps de streaming" tile of the apps screen: the daemon installs the 7 templates (no network).
    auto add_streaming_cmd = [&]() {
        set_busy_toast("Agregando apps de streaming...");
        g_async.post("{\"cmd\":\"apps_add_streaming\"}", [&](const std::string& raw) {
            toast_until = std::chrono::steady_clock::now();
            if (raw.empty() || !aegis::detail::extract_bool(raw, "ok", false)) {
                set_toast("No se pudieron agregar las apps: " + aegis::explain_app_error(aegis::detail::extract_str(raw, "error", "")));
            } else {
                const std::string added = aegis::detail::extract_slice(raw, "added", '[', ']');
                set_toast(added.empty() ? "Las apps de streaming ya estaban agregadas" : "Apps de streaming agregadas");
            }
            refresh_status_async(nullptr);
            dirty = true;
        });
    };

    auto quick_dock_count = [&]() -> int { return st.arcade_active ? 6 : 8; };

    // Closing a wave 7 list screen: go back to where it was opened from, or do what it asked before closing.
    auto adv_close = [&]() {
        aegis::advui::Page* pg = adv_page;
        adv_page = nullptr;
        modal = adv_return;
        dirty = true;
        if (pg == &adv_net && adv_net.take_action() == aegis::advui::NetPage::Action::HIDDEN) {
            // A hidden network needs its name typed: the Wi-Fi prompt of the Hardware screen does it (two steps).
            hw_tab = 0; hw_idx = 0;
            hw_wifi_ssid.clear();
            hw_wifi_psk.clear();
            hw_wifi_prompt = true;
            hw_hidden = true;
            hw_hidden_stage = 1;
            modal = ModalKind::HARDWARE;
            sync_osk_prompt();
        } else if (pg == &adv_sys && adv_sys.restart_asked) {
            adv_sys.restart_asked = false;
            set_toast("Reiniciando interfaz...");
            query_unix_socket(sock_path, R"({"cmd":"power_action","action":"restart_ui"})");
        }
    };

    auto activate_select = [&]() {
        dirty = true;
        if (modal == ModalKind::FIT_TEST) { fit_close(true); return; }
        if (main_pop.open) { main_pop.accept(); return; }  // 0.8.5: the list takes Aceptar first
        if (!notice_retry_app.empty() && modal == ModalKind::NONE && !osk_open && std::chrono::steady_clock::now() < launch_panel_until) {
            const std::string again = notice_retry_app;  // 0.9.0 R3: Aceptar on the "La app se cerro" notice = Reintentar
            notice_retry_app.clear();
            launch_panel_until = std::chrono::steady_clock::now();
            set_toast("Reintentando...");
            launch_app_cmd(again);
            return;
        }
        if (osk_open) {
            std::string* buf = nullptr;
            size_t max_len = 0;
            if (active_text_field(&buf, &max_len) && buf) {
                int r = std::clamp(osk_row, 0, aegis::osk::kRows - 1);
                int c = std::clamp(osk_col, 0, std::max(0, aegis::osk::row_count(osk_board.page, r) - 1));
                const aegis::osk::Act act = aegis::osk::press(aegis::osk::key_at(osk_board.page, r, c), osk_board, *buf, max_len);
                if (act == aegis::osk::Act::CLOSE) {
                    osk_open = false;
                    return;
                }
                if (act == aegis::osk::Act::NONE) {
                    // a page key changed the page: keep the cursor inside the (shorter) row
                    osk_col = std::clamp(osk_col, 0, std::max(0, aegis::osk::row_count(osk_board.page, osk_row) - 1));
                    return;
                }
                osk_open = false;  // Aceptar
            } else {
                osk_open = false;
            }
        }
        if (modal == ModalKind::PAD_WIZARD) {
            return;  // only a pad button moves this screen on; Esc / Back cancels
        }
        if (modal == ModalKind::PADS) {
            if (pads_ui.on_accept(pads_env)) { modal = wiz_return ? ModalKind::SETUP_WIZARD : ModalKind::SETTINGS; wiz_return = false; }
            return;
        }
        if (modal == ModalKind::BACKUP) {
            if (backup_ui.on_accept(backup_env)) {
                if (backup_ui.safe) safe_dismissed = true;  // "stay in safe mode": do not open again by itself
                modal = backup_ui.safe ? ModalKind::NONE : ModalKind::SETTINGS;
            }
            return;
        }
        if (modal == ModalKind::ADV) {
            if (adv_page && adv_page->accept(backup_env)) adv_close();
            return;
        }
        if (modal == ModalKind::UPDATE) {
            if (update_ui.on_accept(backup_env)) {
                if (update_ui.auto_opened) update_dismissed = true;
                modal = update_ui.from_installer ? ModalKind::INSTALLER : (update_ui.auto_opened ? ModalKind::NONE : ModalKind::SETTINGS);
                update_ui.from_installer = false;
            } else if (update_ui.want_explorer) {
                update_ui.want_explorer = false;
                open_rom_explorer();
                set_toast("Elige el archivo .iso");
            }
            return;
        }
        if (modal == ModalKind::PENDING) {
            if (st.pending.empty()) { modal = ModalKind::NONE; return; }
            const std::string pid = st.pending[0].id;
            if (pend_btn == 1) {
                aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, "{\"cmd\":\"pending_reject\",\"id\":\"" + json_escape(pid) + "\"}"));
                if (ns.connected) st.pending = ns.pending;
                set_toast("Paquete rechazado");
                st = fetch_status(sock_path);
            } else if (pend_btn == 0) {
                // Copying a package can take a while (and the disk can be too full): do it in the background and say
                // what is happening ("Instalando: X"), then "Paquete aceptado y aplicado" or "Fallo porque ...".
                const std::string pname = st.pending[0].name.empty() ? std::string("paquete") : st.pending[0].name;
                set_busy_toast("Instalando: " + pname);
                pend_dismissed_id = pid;  // the request stays in the list until the answer comes: do not reopen it
                g_async.post("{\"cmd\":\"pending_approve\",\"id\":\"" + json_escape(pid) + "\"}", [&](const std::string& raw) {
                    if (raw.empty()) {
                        set_toast("Fallo porque el servicio no contesto: espera unos segundos y prueba otra vez");
                    } else if (aegis::detail::extract_bool(raw, "ok", false)) {
                        set_toast("Paquete aceptado y aplicado");
                    } else {
                        std::string why = aegis::detail::extract_str(raw, "error", "");
                        set_toast("Fallo porque " + (why.empty() ? std::string("no se pudo aplicar el paquete") : aegis::explain_error(why)));
                    }
                    refresh_status_async(nullptr);
                    dirty = true;
                });
            } else {
                pend_dismissed_id = pid;
            }
            pend_btn = 0;
            modal = ModalKind::NONE;
            return;
        }
        if (modal == ModalKind::DISPLAY_CONFIRM) {
            const bool keep = (disp_btn == 0);
            aegis::DisplayState ns = aegis::parse_display(query_unix_socket(sock_path, keep ? R"({"cmd":"display_confirm"})" : R"({"cmd":"display_revert"})"));
            if (ns.ok) disp = ns; else refresh_display();
            set_toast(keep ? "Pantalla guardada" : "Se volvio a la configuracion anterior");
            disp_btn = 0;
            modal = ModalKind::SETTINGS;
            return;
        }
        if (modal == ModalKind::SETUP_WIZARD) {
            // First-start guide, 0.9.0 (A#20): 1 language, 2 screen fit, 3 network, 4 pads, 5 phone QR (wizard.hpp).
            // One "Siguiente" per step, Back goes one step back, "Omitir" only on the last step.
            auto wiz_go = [&](int step) {
                wiz_step = std::clamp(step, 0, aegis::wiz::kSteps - 1);
                wiz_btn = 0;
                if (aegis::wiz::kind_of(wiz_step) == aegis::wiz::Kind::PADS) pads_ui.refresh(pads_env);  // count the pads for the pads step
            };
            const aegis::wiz::Act wact = aegis::wiz::act_of(wiz_step, wiz_btn);
            if (wact == aegis::wiz::Act::NEXT) {
                wiz_go(aegis::wiz::next_step(wiz_step));
            } else if (wact == aegis::wiz::Act::BACK) {
                wiz_go(aegis::wiz::prev_step(wiz_step));
            } else if (wact == aegis::wiz::Act::FINISH || wact == aegis::wiz::Act::SKIP) {
                complete_setup_wizard();
            } else {
                switch (aegis::wiz::kind_of(wiz_step)) {
                    case aegis::wiz::Kind::LANG:
                        toggle_language();
                        break;
                    case aegis::wiz::Kind::FIT:
                        fit_open(true);  // the test screen; Aceptar or Atras comes back here
                        break;
                    case aegis::wiz::Kind::NET:
                        hw_tab = 0; hw_idx = 0; hw_wifi_prompt = false; osk_open = false;
                        wiz_return = true;
                        modal = ModalKind::HARDWARE;
                        set_busy_toast("Escaneando...");
                        g_async.post(R"({"cmd":"hw_status"})", [&](const std::string& raw) {
                            aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
                            if (ns.connected) {
                                if (!ns.games_present) ns.games = std::move(st.games);
                                st = std::move(ns);
                            }
                            toast_until = std::chrono::steady_clock::now();
                            dirty = true;
                        });
                        break;
                    case aegis::wiz::Kind::PADS:
                        // Straight to the pad list of wave 3 (mapping wizard for a pad nobody knows). Back returns here.
                        wiz_return = true;
                        pads_ui.open_pad_list(pads_env);
                        modal = ModalKind::PADS;
                        break;
                    default:
                        break;
                }
            }
            return;
        }        if (modal == ModalKind::CONTEXT_MENU) {
            if (ctx_is_game) {
                bool multi_core = (ctx_sys == "arcade" || ctx_sys == "neogeo");
                // Rows: play, favorite, [core], settings of this game, buttons of this game, delete (wave 7 adds the two middle ones).
                const int set_idx = multi_core ? 3 : 2;
                const int rmp_idx = set_idx + 1;
                int del_idx = set_idx + 2;
                if (ctx_idx == set_idx || ctx_idx == rmp_idx) {
                    std::string gname = ctx_title.empty() ? ctx_file : ctx_title;
                    if (ctx_idx == set_idx) adv_game.start(backup_env, ctx_sys, ctx_file, gname);
                    else adv_remap.start(backup_env, ctx_sys, ctx_file, gname);
                    open_adv(ctx_idx == set_idx ? static_cast<aegis::advui::Page*>(&adv_game) : static_cast<aegis::advui::Page*>(&adv_remap), ModalKind::CONTEXT_MENU);
                } else if (ctx_idx == 0) {
                    modal = ModalKind::NONE;
                    query_unix_socket(sock_path, "{\"cmd\":\"arcade_launch\",\"system\":\"" + json_escape(ctx_sys) + "\",\"file\":\"" + json_escape(ctx_file) + "\"}");
                    st = fetch_status(sock_path);
                } else if (ctx_idx == 1) {
                    query_unix_socket(sock_path, "{\"cmd\":\"arcade_toggle_fav\",\"system\":\"" + json_escape(ctx_sys) + "\",\"file\":\"" + json_escape(ctx_file) + "\"}");
                    st = fetch_status(sock_path);
                    set_toast("Favorito actualizado");
                } else if (multi_core && ctx_idx == 2) {
                    // 0.8.5: three cores: a list instead of turning through them.
                    int ci = 0;
                    if (ctx_core == "fbneo_libretro.so") ci = 1;
                    else if (ctx_core == "mame2003_plus_libretro.so") ci = 2;
                    pick_from("Nucleo del juego", {"Auto", "FBNeo", "MAME 2003 Plus"}, ci, [&](int i) {
                        static const char* cores[] = {"auto", "fbneo_libretro.so", "mame2003_plus_libretro.so"};
                        query_unix_socket(sock_path, "{\"cmd\":\"arcade_set_core\",\"system\":\"" + json_escape(ctx_sys) + "\",\"file\":\"" + json_escape(ctx_file) + "\",\"core\":\"" + cores[i] + "\"}");
                        st = fetch_status(sock_path);
                        for (const auto& g : st.games) {
                            if (g.system_key == ctx_sys && g.file_name == ctx_file) { ctx_core = g.core_name; break; }
                        }
                        set_toast(std::string("Nucleo: ") + (i == 0 ? "Auto" : friendly_core(ctx_core)));
                    });
                } else if (ctx_idx == del_idx) {
                    if (!ctx_confirm_del) {
                        ctx_confirm_del = true;
                        set_toast("Pulsa de nuevo para ELIMINAR ROM");
                    } else {
                        query_unix_socket(sock_path, "{\"cmd\":\"arcade_delete_rom\",\"system\":\"" + json_escape(ctx_sys) + "\",\"file\":\"" + json_escape(ctx_file) + "\"}");
                        st = fetch_status(sock_path);
                        modal = ModalKind::NONE;
                        set_toast("ROM eliminada");
                    }
                }
            } else {
                if (ctx_idx == 0) {
                    modal = ModalKind::NONE;
                    launch_app_cmd(ctx_app_id);
                } else if (ctx_idx == 1) {
                    query_unix_socket(sock_path, "{\"cmd\":\"app_toggle_hidden\",\"id\":\"" + json_escape(ctx_app_id) + "\"}");
                    st = fetch_status(sock_path);
                    ctx_app_hidden = !ctx_app_hidden;
                    set_toast(ctx_app_name + (ctx_app_hidden ? " oculta" : " visible"));
                } else if (ctx_idx == 2) {
                    if (ctx_app_custom) {
                        query_unix_socket(sock_path, "{\"cmd\":\"app_remove_custom\",\"id\":\"" + json_escape(ctx_app_id) + "\"}");
                        st = fetch_status(sock_path);
                        modal = ModalKind::NONE;
                        set_toast("Web App eliminada");
                    } else {
                        custom_idx = 0; cust_stage = 0; osk_open = false;
                        modal = ModalKind::CUSTOMIZE;
                    }
                }
            }
            return;
        }
        if (modal == ModalKind::SETTINGS) {
            if (set_focus == 0) {
                set_focus = 1;
                settings_idx = aegis::smenu::first_visible(set_cat, install_row.hidden());
            } else {
                if (aegis::smenu::skipped(set_cat, settings_idx, install_row.hidden())) return;
                trigger_menu_row(set_cat, settings_idx, 0, true);
            }
            return;
        }
        if (modal == ModalKind::ROM_EXPLORER) {
            if (exp_focus == 2 && !exp_vols.empty()) {
                exp_dest_idx = (exp_dest_idx + 1) % int(exp_vols.size());
                set_toast("Destino: " + exp_vols[exp_dest_idx].label);
            } else if (exp_focus == 3) {
                if (st.arcade_importing || aegis::parse_import_progress(st.import_progress_json).active) {
                    // 0.8.7: pressed again while importing: cancel (aegisd finishes the current file and stops)
                    g_async.post(R"({"cmd":"arcade_stop"})", [&](const std::string&) { refresh_status_async(nullptr); });
                    set_toast("Importacion cancelada");
                } else {
                    import_explorer_path(exp_path);
                }
            } else if (exp_focus == 5) {
                // 0.8.7: only the BIOS of this folder (any name, by MD5), the result shows under the bar
                if (exp_path.empty()) return;
                set_busy_toast("Importando BIOS de esta carpeta...");
                g_async.post("{\"cmd\":\"arcade_import_bios_dir\",\"dir\":\"" + json_escape(exp_path) + "\"}", [&](const std::string& raw) {
                    toast_until = std::chrono::steady_clock::now();
                    if (!aegis::detail::extract_bool(raw, "ok", false)) {
                        const std::string why = aegis::detail::extract_str(raw, "error", "");
                        set_toast(why == "import_already_running" ? std::string("Ya hay una importacion en marcha") : aegis::explain_error(why));
                    }
                    refresh_status_async(nullptr);
                    dirty = true;
                });
            } else if (exp_focus == 6) {
                // 0.9.0 R3: a disc the daemon could not classify: ask which console it is (first of the list; the next one comes after)
                const auto unc = aegis::r3::unclassified_of(st);
                if (unc.empty()) return;
                std::vector<std::string> labels;
                for (const auto& ds : aegis::r3::disc_systems()) labels.push_back(ds.label);
                const std::string dpath = unc.front().second;
                pick_from("Que consola es este disco?", labels, 0, [&, dpath](int i) {
                    if (i < 0 || i >= int(aegis::r3::disc_systems().size())) return;
                    const std::string key = aegis::r3::disc_systems()[size_t(i)].key;
                    g_async.post("{\"cmd\":\"arcade_classify\",\"path\":\"" + json_escape(dpath) + "\",\"system\":\"" + key + "\"}", [&](const std::string&) {
                        set_toast("Consola elegida");
                        refresh_status_async(nullptr);
                        dirty = true;
                    });
                });
            } else if (exp_focus == 4) {
                if (st.arcade_scraping) {  // pressed again while searching: cancel
                    g_async.post(R"({"cmd":"arcade_scrape_cancel"})", [&](const std::string&) { refresh_status_async(nullptr); });
                    set_toast("Busqueda de caratulas cancelada");
                } else {
                    g_async.post(R"({"cmd":"arcade_scrape"})", [&](const std::string&) { refresh_status_async(nullptr); });
                    set_toast("Buscando caratulas (Libretro)...");
                }
            } else if (exp_focus == 0 && exp_vol_idx >= 0 && exp_vol_idx < int(exp_vols.size())) {
                browse_explorer_path(exp_vols[exp_vol_idx].mount_point);
                exp_focus = 1;
            } else if (exp_focus == 1) {
                bool has_up = (!exp_path.empty() && exp_path != "/");
                if (has_up && exp_row == 0) {
                    size_t sl = exp_path.find_last_of('/');
                    std::string up = (sl == std::string::npos || sl == 0) ? "/" : exp_path.substr(0, sl);
                    browse_explorer_path(up);
                } else {
                    int ei = exp_row - (has_up ? 1 : 0);
                    if (ei >= 0 && ei < int(exp_entries.size())) {
                        const auto& ent = exp_entries[ei];
                        if (ent.is_dir) browse_explorer_path(ent.path);
                        else if (aegis::isoui::is_iso_path(ent.path)) iso_chosen(ent.path);
                        else import_explorer_path(ent.path);
                    }
                }
            }
            return;
        }
        if (modal == ModalKind::INSTALLER) {
            if (st.install_active) return;
            if (st.install_done) { modal = ModalKind::NONE; return; }
            if (install_idx >= 0 && install_idx < int(st.install_disks.size())) {
                if (st.install_disks[install_idx].existing) {  // 0.9.1: never wipe a disk that holds AegisOS without asking
                    install_existing(st.install_disks[install_idx]);
                    return;
                }
                if (!install_confirm) {
                    install_confirm = true;
                } else {
                    install_confirm = false;
                    install_go(st.install_disks[install_idx].device, false);
                }
            } else {
                modal = ModalKind::SETTINGS;
            }
            return;
        }
        if (modal == ModalKind::CUSTOMIZE) {
            if (cust_stage == 1) {
                if (cust_mode == 3 || cust_mode == 4) {  // 0.9.0 R3: Jellyfin / Plex
                    const std::string addr = aegis::r3::clean_server_address(cust_url);
                    if (addr.empty()) { set_toast("Falta la direccion del servidor"); return; }
                    set_busy_toast("Agregando servidor...");
                    g_async.post("{\"cmd\":\"apps_add_media_server\",\"type\":\"" + std::string(cust_mode == 3 ? "jellyfin" : "plex") + "\",\"url\":\"" + json_escape(addr) + "\"}", [&](const std::string& raw) {
                        toast_until = std::chrono::steady_clock::now();
                        if (raw.empty() || !aegis::detail::extract_bool(raw, "ok", false)) set_toast("No se pudo agregar el servidor: " + aegis::explain_app_error(aegis::detail::extract_str(raw, "error", "")));
                        else set_toast("Servidor agregado");
                        refresh_status_async(nullptr);
                        dirty = true;
                    });
                    cust_stage = 0;
                    osk_open = false;
                    return;
                }
                if (cust_mode == 2) {
                    set_busy_toast("Importando catalogo JSON...");
                    std::string cmd = "{\"cmd\":\"app_import_manifest\",\"url\":\"" + json_escape(cust_url) + "\"}";
                    g_async.post(cmd, [&](const std::string&) {
                        refresh_status_async([&]() { set_toast("Catalogo importado"); });
                    });
                    cust_stage = 0;
                    osk_open = false;
                    return;
                }
                if (cust_mode == 0 && cust_url.empty()) cust_url = "https://";
                cust_stage = 2;
                sync_osk_prompt();
                return;
            }
            if (cust_stage == 2) {
                std::string cmd;
                if (cust_mode == 1) {
                    set_busy_toast("Instalando paquete / AppImage...");
                    cmd = "{\"cmd\":\"app_install_native\",\"path\":\"" + json_escape(cust_url) + "\",\"title\":\"" + json_escape(cust_name) + "\"}";
                } else {
                    set_toast("Extrayendo favicon y agregando...");
                    cmd = "{\"cmd\":\"app_add_custom\",\"url\":\"" + json_escape(cust_url) + "\",\"title\":\"" + json_escape(cust_name) + "\"}";
                }
                g_async.post(cmd, [&](const std::string&) { refresh_status_async(nullptr); });
                cust_stage = 0;
                osk_open = false;
                return;
            }
            if (custom_idx == 0) {
                cust_mode = 0;
                cust_url = "https://";
                cust_name.clear();
                cust_stage = 1;
                sync_osk_prompt();
            } else if (custom_idx == 1) {
                cust_mode = 1;
                cust_url.clear();
                cust_name.clear();
                cust_stage = 1;
                sync_osk_prompt();
            } else if (custom_idx == 2) {
                cust_mode = 2;
                cust_url = "https://";
                cust_name.clear();
                cust_stage = 1;
                sync_osk_prompt();
            } else if (custom_idx == 3) {
                set_busy_toast("Buscando AegisBundle en USB...");
                g_async.post(R"({"cmd":"bundle_usb_scan"})", [&](const std::string&) {
                    refresh_status_async([&]() { set_toast("Importacion USB completada"); });
                });
            } else if (custom_idx == 4) {
                set_toast("Abre http://" + st.ip + ":8765/apps");
            } else if (custom_idx == 5) {
                add_streaming_cmd();  // 0.9.0 R3: same command as the tile of the apps screen
            } else if (custom_idx == 6 || custom_idx == 7) {
                cust_mode = custom_idx == 6 ? 3 : 4;  // Jellyfin / Plex: only the address is typed
                cust_url.clear();
                cust_name.clear();
                cust_stage = 1;
                sync_osk_prompt();
            } else {
                int ai = custom_idx - kCustFixed;
                if (ai >= 0 && ai < int(st.apps.size())) {
                    aegis::DaemonStatus ns = aegis::parse_daemon_status(query_unix_socket(sock_path, "{\"cmd\":\"app_toggle_hidden\",\"id\":\"" + json_escape(st.apps[ai].id) + "\"}"));
                    if (ns.connected && !ns.apps.empty()) {
                        st.apps = std::move(ns.apps);
                    } else {
                        st = fetch_status(sock_path);
                    }
                    set_toast(st.apps[ai].name + (st.apps[ai].hidden ? " oculta del Inicio" : " visible en Inicio"));
                }
            }
            return;
        }
        if (modal == ModalKind::HARDWARE) {
            if (hw_wifi_prompt) {
                if (hw_hidden && hw_hidden_stage == 1) {
                    // Hidden network (wave 7C): first its name, then its key.
                    if (hw_wifi_ssid.empty()) { set_toast("Escribe el nombre de la red"); return; }
                    hw_hidden_stage = 2;
                    hw_wifi_psk.clear();
                    sync_osk_prompt();
                    return;
                }
                set_busy_toast("Conectando a " + hw_wifi_ssid + "...");
                std::string ccmd = "{\"cmd\":\"hw_wifi_connect\",\"ssid\":\"" + json_escape(hw_wifi_ssid) + "\",\"password\":\"" + json_escape(hw_wifi_psk) + "\"" + (hw_hidden ? ",\"hidden\":true" : "") + "}";
                hw_hidden = false;
                hw_hidden_stage = 0;
                hw_wifi_prompt = false;
                hw_wifi_psk.clear();
                osk_open = false;
                g_async.post(ccmd, [&](const std::string&) {
                    refresh_status_async([&]() { set_toast(st.wifi_connected ? ("Wi-Fi: " + st.wifi_ssid) : "Wi-Fi enviado"); });
                });
                return;
            }
            if (hw_idx < 0) { hw_idx = 0; return; }
            if (hw_tab == 0) {
                if (hw_idx == 0) {
                    set_busy_toast("Escaneando...");
                    if (!g_async.post(R"({"cmd":"hw_wifi_scan"})", [&](const std::string& raw) {
                            aegis::DaemonStatus ns = aegis::parse_daemon_status(raw);
                            auto done = [&]() { set_toast("Redes: " + std::to_string(st.wifi_nets.size())); };
                            if (ns.connected) {
                                if (!ns.games_present) ns.games = std::move(st.games);
                                st = std::move(ns);
                                done();
                                dirty = true;
                            } else {
                                refresh_status_async(done);
                            }
                        })) {
                        set_toast("Escaneando...");  // a scan is already running
                    }
                } else if (st.wifi_connected && hw_idx == 1) {
                    query_unix_socket(sock_path, R"({"cmd":"hw_wifi_disconnect"})");
                    st = fetch_status(sock_path);
                    set_toast("Wi-Fi desconectado");
                } else {
                    int off = st.wifi_connected ? 2 : 1;
                    int ni = hw_idx - off;
                    if (ni >= 0 && ni < int(st.wifi_nets.size())) {
                        const auto& net = st.wifi_nets[ni];
                        if (net.security == "OPEN") {
                            std::string ccmd = "{\"cmd\":\"hw_wifi_connect\",\"ssid\":\"" + json_escape(net.ssid) + "\",\"password\":\"\"}";
                            std::string ssid_copy = net.ssid;
                            set_busy_toast("Conectando a " + ssid_copy + "...");
                            g_async.post(ccmd, [&, ssid_copy](const std::string&) {
                                refresh_status_async([&, ssid_copy]() { set_toast("Conectado: " + ssid_copy); });
                            });
                        } else {
                            hw_wifi_ssid = net.ssid;
                            hw_wifi_psk.clear();
                            hw_wifi_prompt = true;
                            sync_osk_prompt();
                        }
                    }
                }
            } else if (hw_tab == 1) {
                if (hw_idx == 0) {
                    std::string cmd = st.bt_powered ? R"({"cmd":"hw_bt_power","enabled":false})" : R"({"cmd":"hw_bt_power","enabled":true})";
                    query_unix_socket(sock_path, cmd);
                    st = fetch_status(sock_path);
                    set_toast(st.bt_powered ? "Bluetooth encendido" : "Bluetooth apagado");
                } else if (hw_idx == 1) {
                    set_busy_toast("Escaneando...");
                    bt_pending = "bt_searching";  // shown until the daemon answers (the scan blocks for several seconds)
                    g_async.post(R"({"cmd":"hw_bt_scan"})", [&](const std::string&) {
                        refresh_status_async([&]() {
                            bt_pending.clear();
                            set_toast("Bluetooth: " + std::to_string(st.bt_devs.size()) + " dispositivos");
                        });
                    });
                } else {
                    int di = hw_idx - 2;
                    if (di >= 0 && di < int(st.bt_devs.size())) {
                        const auto& d = st.bt_devs[di];
                        std::string bcmd = std::string(d.connected ? "{\"cmd\":\"hw_bt_disconnect\",\"mac\":\"" : "{\"cmd\":\"hw_bt_connect\",\"mac\":\"") + json_escape(d.mac) + "\"}";
                        const bool was_connected = d.connected;
                        const std::string dev_name = d.name;
                        set_busy_toast(was_connected ? "Desconectando..." : "Conectando...");
                        bt_pending = was_connected ? "" : "bt_pairing";
                        const long long seq0 = st.bt_op_seq;  // L-5: only an op newer than this one is our answer
                        g_async.post(bcmd, [&, was_connected, dev_name, seq0](const std::string&) {
                            refresh_status_async([&, was_connected, dev_name, seq0]() {
                                bt_pending.clear();
                                const bool fresh = st.bt_op_seq > seq0;
                                const bool good = fresh && (st.bt_op_code == "bt_connected" || st.bt_op_code == "bt_paired");
                                if (was_connected) set_toast("BT desconectado");
                                else if (fresh && st.bt_op_code.rfind("bt_failed", 0) == 0) set_toast("Bluetooth: no se pudo, lee el aviso");
                                else if (good) set_toast("BT: " + dev_name);
                                else set_toast("Bluetooth: sigue en curso, mira el aviso");  // timed out here, daemon still working
                            });
                        });
                    }
                }
            } else {
                if (hw_idx == 0) {
                    int nv = (st.audio_vol_pct + 10) > 100 ? 20 : (st.audio_vol_pct + 10);
                    query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_volume\",\"percent\":" + std::to_string(nv) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Volumen: " + std::to_string(st.audio_vol_pct) + "%");
                } else {
                    int si = hw_idx - 1;
                    if (si >= 0 && si < int(st.audio_sinks.size())) {
                        std::string acmd = "{\"cmd\":\"hw_audio_select\",\"id\":\"" + json_escape(st.audio_sinks[si].id) + "\"}";
                        query_unix_socket(sock_path, acmd);
                        st = fetch_status(sock_path);
                        set_toast("Audio: " + st.audio_active_label);
                    }
                }
            }
            return;
        }
        if (modal == ModalKind::QUICK_DOCK) {
            if (st.arcade_active) {
                if (quick_idx == 0) {
                    query_unix_socket(sock_path, R"({"cmd":"retro_cmd","action":"PAUSE_TOGGLE"})");
                    set_toast("Reanudar / Pausa");
                    modal = ModalKind::NONE;
                } else if (quick_idx == 1) {
                    query_unix_socket(sock_path, R"({"cmd":"retro_cmd","action":"SAVE_STATE"})");
                    set_toast("Estado guardado");
                    modal = ModalKind::NONE;
                } else if (quick_idx == 2) {
                    query_unix_socket(sock_path, R"({"cmd":"retro_cmd","action":"LOAD_STATE"})");
                    set_toast("Estado cargado");
                    modal = ModalKind::NONE;
                } else if (quick_idx == 3) {
                    query_unix_socket(sock_path, R"({"cmd":"retro_cmd","action":"MENU_TOGGLE"})");
                    set_toast("Menu RetroArch");
                    modal = ModalKind::NONE;
                } else if (quick_idx == 4) {
                    query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                    modal = ModalKind::NONE;
                    mode = ScreenMode::ARCADE_GAMES;
                    st = fetch_status(sock_path);
                } else {
                    query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                    modal = ModalKind::NONE;
                    mode = ScreenMode::STREAMING;
                    st = fetch_status(sock_path);
                }
            } else {
                if (quick_idx == 0) {
                    if (st.app_active) query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                    modal = ModalKind::NONE;
                    mode = ScreenMode::STREAMING;
                    st = fetch_status(sock_path);
                } else if (quick_idx == 1) {
                    if (st.app_active) query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                    modal = ModalKind::NONE;
                    mode = ScreenMode::ARCADE_WHEEL;
                    st = fetch_status(sock_path);
                } else if (quick_idx == 2) {
                    if (st.app_active) {
                        query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                        modal = ModalKind::NONE;
                        st = fetch_status(sock_path);
                    } else {
                        modal = ModalKind::NONE;
                        mode = ScreenMode::ALL_APPS;
                        all_apps_idx = 0;
                    }
                } else if (quick_idx == 3) {
                    modal = ModalKind::SETTINGS;
                    set_focus = 0; settings_idx = 0;
                } else if (quick_idx == 4) {
                    modal = ModalKind::HEALTH;
                } else if (quick_idx == 5) {
                    modal = ModalKind::HELP;
                } else if (quick_idx == 6) {
                    // Screen size (moved here from the pad's Guide button): 5 % bigger each time, after 130 % back to 80 %.
                    int ns = st.ui_scale_pct >= 130 ? 80 : aegis::next_scale_pct(st.ui_scale_pct, 1);
                    apply_ui_prefs_cmd("{\"cmd\":\"set_ui_prefs\",\"ui_scale_pct\":" + std::to_string(ns) + "}", "Escala UI: " + std::to_string(ns) + "%");
                } else {
                    modal = ModalKind::NONE;
                }
            }
            return;
        }
        if (modal == ModalKind::HEALTH || modal == ModalKind::HELP) {
            modal = ModalKind::NONE;  // any "accept" closes these reading screens
            return;
        }
        if (modal == ModalKind::WEB_HINT) {
            modal = ModalKind::NONE;
            return;
        }

        if (top_focus >= 0) {
            if (top_focus == 0) { mode = ScreenMode::STREAMING; query_unix_socket(sock_path, R"({"cmd":"notify_console","system":"tv"})"); }
            else if (top_focus == 1) { mode = ScreenMode::ARCADE_WHEEL; query_unix_socket(sock_path, R"({"cmd":"notify_console","system":"tv"})"); }
            else if (top_focus == 2) { mode = ScreenMode::ALL_APPS; all_apps_idx = 0; }
            else if (top_focus == 3) { modal = ModalKind::SETTINGS; set_focus = 0; settings_idx = 0; confirm_reboot = false; confirm_poweroff = false; confirm_forget = false; }
            else if (top_focus == 4) { open_power_menu(); }  // 0.9.0 R3: Energia, same list and confirmation as in Ajustes
            top_focus = -1;
            return;
        }

        auto launch_app_id = [&](const std::string& aid) {
            if (aid == "app_store") {
                custom_idx = 0;
                cust_stage = 0;
                osk_open = false;
                modal = ModalKind::CUSTOMIZE;
                return;
            }
            launch_app_cmd(aid);
        };

        if (mode == ScreenMode::STREAMING) {
            auto vis_apps = visible_dock_apps();
            if (stream_focus == 0 && !vis_apps.empty()) {
                launch_app_id(st.apps[vis_apps[0]].id);
            } else if (stream_focus == 3 && strip_idx >= 0 && strip_idx < int(home_strip_games.size())) {
                const aegis::ArcadeGameItem& sg = home_strip_games[size_t(strip_idx)];  // 0.9.0 R3: same launch as Continuar jugando
                query_unix_socket(sock_path, "{\"cmd\":\"arcade_launch\",\"system\":\"" + json_escape(sg.system_key) + "\",\"file\":\"" + json_escape(sg.file_name) + "\"}");
                st = fetch_status(sock_path);
            } else if (stream_focus == 1) {
                mode = ScreenMode::ALL_APPS;
                all_apps_idx = 0;
            } else if (stream_focus == 2 && dock_idx >= 0 && dock_idx < int(vis_apps.size())) {
                launch_app_id(st.apps[vis_apps[dock_idx]].id);
            }
        } else if (mode == ScreenMode::ARCADE_WHEEL) {
            if (wheel_btn == 2) {
                open_rom_explorer();
            } else if (wheel_idx >= 0 && wheel_idx < int(systems.size()) && systems[wheel_idx].key == aegis::hub::kContinue) {
                // 0.9.0 (A#10): "Continuar jugando" starts the last game at once.
                aegis::ArcadeGameItem lg;
                if (aegis::hub::last_game(st.recents, st.games, &lg)) {
                    query_unix_socket(sock_path, "{\"cmd\":\"arcade_launch\",\"system\":\"" + json_escape(lg.system_key) + "\",\"file\":\"" + json_escape(lg.file_name) + "\"}");
                    st = fetch_status(sock_path);
                }
            } else {
                mode = ScreenMode::ARCADE_GAMES;
                game_idx = 0;
                game_scroll = 0;
                game_focus = 0;
                if (wheel_idx >= 0 && wheel_idx < int(systems.size()) && systems[wheel_idx].key == kSearchKey) {
                    rom_search.clear();
                    rom_search_active = true;  // the search row opens the keyboard at once
                    sync_osk_prompt();
                    game_focus = 5;
                }
            }
        } else if (mode == ScreenMode::ARCADE_GAMES) {
            const auto& cur_sys = systems[wheel_idx];
            auto g_list = games_for_system(st.games, cur_sys.key, rom_search);
            if (game_focus == 5) {
                rom_search_active = !rom_search_active;
                if (rom_search_active) sync_osk_prompt();
                else { osk_open = false; aegis::search::remember(g_search_hist, rom_search); aegis::search::save(aegis_file("ui_search.txt"), g_search_hist); }
                return;
            }
            if (game_focus == 6) {  // 0.9.0 (A#12): order A-Z / Reciente / Original
                g_order = aegis::glist::next_order(g_order);
                game_idx = 0; game_scroll = 0;
                set_toast(std::string("Orden: ") + aegis::glist::order_label(g_order));
                return;
            }
            if (game_focus == 7) {  // 0.9.0 (A#12): filter Todos / Favoritos / Sin caratula
                g_filter = aegis::glist::next_filter(g_filter);
                game_idx = 0; game_scroll = 0;
                set_toast(std::string("Filtro: ") + aegis::glist::filter_label(g_filter));
                return;
            }
            if (game_focus == 4) {
                rom_search_active = false;
                rom_search.clear();
                mode = ScreenMode::ARCADE_WHEEL;
                return;
            }
            if (g_list.empty() && cur_sys.key == kSearchKey && rom_search.empty() && !g_search_hist.empty() && (game_focus == 0 || game_focus == 3)) {
                // 0.9.0 (A#14): Enter on the empty search loads one of the last 5 searches.
                rom_search = g_search_hist[size_t(std::clamp(hist_pick, 0, int(g_search_hist.size()) - 1))];
                game_idx = 0; game_scroll = 0;
                return;
            }
            if (g_list.empty()) {
                return;
            }
            if (game_idx >= int(g_list.size())) game_idx = int(g_list.size()) - 1;
            if (cur_sys.key == kSearchKey && !rom_search.empty()) { aegis::search::remember(g_search_hist, rom_search); aegis::search::save(aegis_file("ui_search.txt"), g_search_hist); }
            const auto& g = g_list[game_idx];
            if (game_focus == 0 || game_focus == 3) {
                std::string cmd = "{\"cmd\":\"arcade_launch\",\"system\":\"" + json_escape(g.system_key) + "\",\"file\":\"" + json_escape(g.file_name) + "\"}";
                query_unix_socket(sock_path, cmd);
                st = fetch_status(sock_path);
            } else if (game_focus == 1) {
                std::string cmd = "{\"cmd\":\"arcade_toggle_fav\",\"system\":\"" + json_escape(g.system_key) + "\",\"file\":\"" + json_escape(g.file_name) + "\"}";
                query_unix_socket(sock_path, cmd);
                st = fetch_status(sock_path);
            } else if (game_focus == 2) {
                open_rom_explorer();
            }
        } else if (mode == ScreenMode::ALL_APPS) {
            if (all_apps_idx >= 0 && all_apps_idx < int(st.apps.size())) {
                launch_app_id(st.apps[all_apps_idx].id);
            } else if (all_apps_idx == int(st.apps.size())) {
                add_streaming_cmd();
            }
        }
    };

    // 0.9.0 (A#14): "/" or the pad Y: the search in ALL consoles (the virtual row "Buscar en todas las consolas").
    auto open_global_search = [&]() {
        dirty = true;
        if (modal != ModalKind::NONE || st.arcade_active || st.app_active) return;
        const int at = aegis::find_system_index(systems, kSearchKey);
        if (at < 0) return;
        wheel_idx = at;
        mode = ScreenMode::ARCADE_GAMES;
        top_focus = -1;
        rom_search.clear();
        rom_search_active = true;
        hist_pick = 0;
        game_idx = 0; game_scroll = 0; game_focus = 5;
        sync_osk_prompt();
    };

    auto handle_nav = [&](const std::string& dir) {
        dirty = true;
        if (main_pop.open) { main_pop.nav(dir); return; }  // 0.8.5: while the list is open it takes every direction
        if (dir == "back" && !notice_retry_app.empty() && modal == ModalKind::NONE && !osk_open) {  // 0.9.0 R3: Volver closes the notice
            notice_retry_app.clear();
            launch_panel_until = std::chrono::steady_clock::now();
            return;
        }
        if (modal == ModalKind::FIT_TEST) {
            if (dir == "back") fit_close(false);
            else if (dir == "left" || dir == "down") fit_pct = aegis::fit::step_pct(fit_pct, -1);
            else if (dir == "right" || dir == "up") fit_pct = aegis::fit::step_pct(fit_pct, 1);
            return;
        }
        if (osk_open) {
            if (dir == "back") {
                osk_open = false;
                return;
            }
            const int okc = std::max(1, aegis::osk::row_count(osk_board.page, osk_row));
            if (dir == "up") osk_row = (osk_row + aegis::osk::kRows - 1) % aegis::osk::kRows;
            else if (dir == "down") osk_row = (osk_row + 1) % aegis::osk::kRows;
            else if (dir == "left") osk_col = (osk_col + okc - 1) % okc;
            else if (dir == "right") osk_col = (osk_col + 1) % okc;
            osk_col = std::clamp(osk_col, 0, std::max(1, aegis::osk::row_count(osk_board.page, osk_row)) - 1);
            return;
        }
        if (modal == ModalKind::HEALTH || modal == ModalKind::HELP) {
            if (dir == "back") modal = ModalKind::NONE;
            return;
        }
        if (dir == "page_next" || dir == "page_prev") {
            // 0.9.0 R4 (padnav.hpp): LB / RB. Ajustes = category, Conectividad = tab, other lists = a page of 5 (no wrap).
            const bool fwd = (dir == "page_next");
            namespace pn = aegis::padnav;
            if (modal == ModalKind::SETTINGS) {
                set_cat = pn::cycle(set_cat, kSettingsCatCount, fwd);
                settings_idx = (set_focus == 1) ? aegis::smenu::first_visible(set_cat, install_row.hidden()) : 0;
            } else if (modal == ModalKind::HARDWARE && !hw_wifi_prompt) {
                hw_tab = pn::cycle(hw_tab, 3, fwd);
                hw_idx = -1;
            } else if (modal == ModalKind::ROM_EXPLORER) {
                const bool has_up = (!exp_path.empty() && exp_path != "/");
                const int total_rows = int(exp_entries.size()) + (has_up ? 1 : 0);
                if (exp_focus == 0) exp_vol_idx = pn::page_move(exp_vol_idx, int(exp_vols.size()), pn::kPageRows, fwd);
                else if (exp_focus == 1) exp_row = pn::page_move(exp_row, total_rows, pn::kPageRows, fwd);
            } else if (modal == ModalKind::CUSTOMIZE && cust_stage == 0) {
                custom_idx = pn::page_move(custom_idx, kCustFixed + int(st.apps.size()), pn::kPageRows, fwd);
            } else if (modal == ModalKind::INSTALLER) {
                install_confirm = false;
                install_idx = pn::page_move(install_idx, int(st.install_disks.size()) + 1, pn::kPageRows, fwd);
            } else if (modal == ModalKind::NONE && top_focus < 0 && mode == ScreenMode::ARCADE_WHEEL && wheel_btn == 0 && !systems.empty()) {
                wheel_idx = pn::page_move(wheel_idx, int(systems.size()), pn::kPageRows, fwd);
            } else if (modal == ModalKind::NONE && top_focus < 0 && mode == ScreenMode::ALL_APPS) {
                all_apps_idx = pn::page_move(all_apps_idx, int(st.apps.size()) + 1, pn::kPageRows, fwd);
            }
            return;
        }
        if (modal == ModalKind::PAD_WIZARD) {
            if (dir == "back") {
                padw_step = 0;
                modal = ModalKind::SETTINGS;
            }
            return;
        }
        if (modal == ModalKind::PADS) {
            if (pads_ui.on_dir(dir, pads_env)) { modal = wiz_return ? ModalKind::SETUP_WIZARD : ModalKind::SETTINGS; wiz_return = false; }
            return;
        }
        if (modal == ModalKind::BACKUP) {
            if (backup_ui.on_dir(dir, backup_env)) {
                if (backup_ui.safe) safe_dismissed = true;
                modal = backup_ui.safe ? ModalKind::NONE : ModalKind::SETTINGS;
            }
            return;
        }
        if (modal == ModalKind::ADV) {
            if (adv_page && adv_page->on_dir(dir, backup_env)) adv_close();
            return;
        }
        if (modal == ModalKind::UPDATE) {
            if (update_ui.on_dir(dir, backup_env)) {
                if (update_ui.auto_opened) update_dismissed = true;
                modal = update_ui.from_installer ? ModalKind::INSTALLER : (update_ui.auto_opened ? ModalKind::NONE : ModalKind::SETTINGS);
                update_ui.from_installer = false;
            }
            return;
        }
        if (modal == ModalKind::PENDING) {
            if (dir == "up" || dir == "left") pend_btn = (pend_btn + 2) % 3;
            else if (dir == "down" || dir == "right") pend_btn = (pend_btn + 1) % 3;
            else if (dir == "back") {
                if (!st.pending.empty()) pend_dismissed_id = st.pending[0].id;
                pend_btn = 0;
                modal = ModalKind::NONE;
            }
            return;
        }
        if (modal == ModalKind::DISPLAY_CONFIRM) {
            if (dir == "up" || dir == "left" || dir == "down" || dir == "right") disp_btn = 1 - disp_btn;
            else if (dir == "back") {
                aegis::DisplayState ns = aegis::parse_display(query_unix_socket(sock_path, R"({"cmd":"display_revert"})"));
                if (ns.ok) disp = ns; else refresh_display();
                set_toast("Se volvio a la configuracion anterior");
                disp_btn = 0;
                modal = ModalKind::SETTINGS;
            }
            return;
        }
        if (modal == ModalKind::SETUP_WIZARD) {
            const int max_b = aegis::wiz::button_count(wiz_step);
            if (dir == "up" || dir == "left") wiz_btn = (wiz_btn + max_b - 1) % max_b;
            else if (dir == "down" || dir == "right") wiz_btn = (wiz_btn + 1) % max_b;
            else if (dir == "back") {
                if (wiz_step > 0) { wiz_step--; wiz_btn = 0; wiz_confirm_skip = false; }
                else if (!wiz_confirm_skip) {
                    wiz_confirm_skip = true;
                    set_toast("Pulsa Atras otra vez para omitir la guia");
                } else complete_setup_wizard();
            }
            if (dir != "back") wiz_confirm_skip = false;
            return;
        }
        if (modal == ModalKind::CONTEXT_MENU) {
            int max_c = ctx_is_game ? ((ctx_sys == "arcade" || ctx_sys == "neogeo") ? 6 : 5) : 3;
            if (dir == "up") { ctx_confirm_del = false; ctx_idx = (ctx_idx + max_c - 1) % max_c; }
            else if (dir == "down") { ctx_confirm_del = false; ctx_idx = (ctx_idx + 1) % max_c; }
            else if ((dir == "left" || dir == "right") && ctx_is_game && (ctx_sys == "arcade" || ctx_sys == "neogeo") && ctx_idx == 2) {
                activate_select();
            } else if (dir == "back") {
                ctx_confirm_del = false;
                modal = ModalKind::NONE;
            }
            return;
        }
        if (modal == ModalKind::SETTINGS) {
            if (aegis::smenu::skipped(set_cat, settings_idx, install_row.hidden())) settings_idx = aegis::smenu::step_row(set_cat, settings_idx, 1, install_row.hidden());
            if (set_focus == 0) {
                if (dir == "up") { set_cat = (set_cat + kSettingsCatCount - 1) % kSettingsCatCount; settings_idx = 0; }
                else if (dir == "down") { set_cat = (set_cat + 1) % kSettingsCatCount; settings_idx = 0; }
                else if (dir == "right") { set_focus = 1; settings_idx = aegis::smenu::first_visible(set_cat, install_row.hidden()); }
                else if (dir == "back") { modal = ModalKind::NONE; confirm_reboot = false; confirm_poweroff = false; confirm_forget = false; }
            } else {
                // Rows that change with left / right (the others: left goes back to the category list).
                bool is_horiz_row = menu_row_is_horizontal(set_cat, settings_idx);
                if (dir == "up") settings_idx = aegis::smenu::step_row(set_cat, settings_idx, -1, install_row.hidden());
                else if (dir == "down") settings_idx = aegis::smenu::step_row(set_cat, settings_idx, 1, install_row.hidden());
                else if (dir == "left") {
                    if (is_horiz_row) trigger_menu_row(set_cat, settings_idx, -1, false);
                    else set_focus = 0;
                } else if (dir == "right") {
                    if (is_horiz_row) trigger_menu_row(set_cat, settings_idx, 1, false);
                } else if (dir == "back") {
                    set_focus = 0;
                    confirm_reboot = false;
                    confirm_poweroff = false;
                }
            }
            return;
        }
        if (modal == ModalKind::INSTALLER) {
            if (dir == "back") { install_confirm = false; modal = ModalKind::SETTINGS; return; }
            int max_i = int(st.install_disks.size()) + 1;
            if (dir == "up") { install_confirm = false; install_idx = (install_idx + max_i - 1) % max_i; }
            else if (dir == "down") { install_confirm = false; install_idx = (install_idx + 1) % max_i; }
            return;
        }
        if (modal == ModalKind::CUSTOMIZE) {
            if (cust_stage > 0) {
                if (dir == "back") { cust_stage = 0; osk_open = false; }
                return;
            }
            if (dir == "back") { modal = ModalKind::SETTINGS; return; }
            int max_c = kCustFixed + int(st.apps.size());
            if (dir == "up") custom_idx = (custom_idx + max_c - 1) % max_c;
            else if (dir == "down") custom_idx = (custom_idx + 1) % max_c;
            else if (dir == "left" || dir == "right") {
                int ai = custom_idx - kCustFixed;
                int dlt = (dir == "left") ? -1 : 1;
                if (ai >= 0 && ai < int(st.apps.size()) && (ai + dlt) >= 0 && (ai + dlt) < int(st.apps.size())) {
                    std::string cmd = "{\"cmd\":\"app_reorder\",\"id\":\"" + json_escape(st.apps[ai].id) + "\",\"delta\":" + std::to_string(dlt) + "}";
                    query_unix_socket(sock_path, cmd);
                    st = fetch_status(sock_path);
                    custom_idx += dlt;
                }
            }
            return;
        }
        if (modal == ModalKind::HARDWARE) {
            if (hw_wifi_prompt) {
                if (dir == "back") { hw_wifi_prompt = false; hw_wifi_psk.clear(); osk_open = false; hw_hidden = false; hw_hidden_stage = 0; }
                return;
            }
            if (dir == "back") {
                if (wiz_return) { wiz_return = false; modal = ModalKind::SETUP_WIZARD; }
                else modal = ModalKind::SETTINGS;
                return;
            }
            int max_rows = 1;
            if (hw_tab == 0) max_rows = 1 + (st.wifi_connected ? 1 : 0) + int(st.wifi_nets.size());
            else if (hw_tab == 1) max_rows = 2 + int(st.bt_devs.size());
            else max_rows = 1 + int(st.audio_sinks.size());

            if (hw_idx < 0) {
                if (dir == "left") hw_tab = (hw_tab + 2) % 3;
                else if (dir == "right") hw_tab = (hw_tab + 1) % 3;
                else if (dir == "down") hw_idx = 0;
            } else {
                if (dir == "up") hw_idx = (hw_idx > 0) ? (hw_idx - 1) : -1;
                else if (dir == "down") hw_idx = std::min(max_rows - 1, hw_idx + 1);
                else if (hw_tab == 2 && hw_idx == 0 && (dir == "left" || dir == "right")) {
                    int nv = std::max(0, std::min(100, st.audio_vol_pct + (dir == "right" ? 10 : -10)));
                    query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_volume\",\"percent\":" + std::to_string(nv) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Volumen: " + std::to_string(st.audio_vol_pct) + "%");
                } else if (dir == "left") {
                    hw_tab = (hw_tab + 2) % 3; hw_idx = -1;
                } else if (dir == "right") {
                    hw_tab = (hw_tab + 1) % 3; hw_idx = -1;
                }
            }
            return;
        }
        if (modal == ModalKind::QUICK_DOCK) {
            int qn = quick_dock_count();
            if (dir == "left" || dir == "up") quick_idx = (quick_idx + qn - 1) % qn;
            else if (dir == "right" || dir == "down") quick_idx = (quick_idx + 1) % qn;
            else if (dir == "back") modal = ModalKind::NONE;
            return;
        }
        if (modal == ModalKind::WEB_HINT) {
            if (dir == "back") modal = ModalKind::NONE;
            return;
        }
        if (modal == ModalKind::ROM_EXPLORER) {
            bool has_up = (!exp_path.empty() && exp_path != "/");
            int total_rows = int(exp_entries.size()) + (has_up ? 1 : 0);
            if (dir == "back") {
                if (st.arcade_scraping) g_async.post(R"({"cmd":"arcade_scrape_cancel"})");  // leaving: stop the cover search
                modal = ModalKind::NONE;
                return;
            }
            if (exp_focus >= 2 && exp_focus <= 6) {
                // 0.9.0 R3: two rows. Row 1: Destino (2), Importar ROMs (3). Row 2: Importar BIOS (5), Solo caratulas (4), Elegir consola (6).
                exp_focus = aegis::r3::explorer_move(exp_focus, dir, !aegis::r3::unclassified_of(st).empty());
            } else if (exp_focus == 0) {
                int vn = std::max(1, int(exp_vols.size()));
                if (dir == "up") { if (exp_vol_idx > 0) --exp_vol_idx; else exp_focus = 5; }
                else if (dir == "down") exp_vol_idx = (exp_vol_idx + 1) % vn;
                else if (dir == "right") exp_focus = 1;
            } else {
                if (dir == "up") { if (exp_row > 0) --exp_row; else exp_focus = 4; }
                else if (dir == "down" && total_rows > 0) exp_row = (exp_row + 1) % total_rows;
                else if (dir == "left") exp_focus = 0;
            }
            return;
        }

        if (top_focus >= 0) {
            if (dir == "left") top_focus = std::max(0, top_focus - 1);
            else if (dir == "right") top_focus = std::min(aegis::r3::kTopFocusMax, top_focus + 1);
            else if (dir == "down" || dir == "back") top_focus = -1;
            return;
        }

        if (mode == ScreenMode::STREAMING) {
            if (stream_focus == 0) {
                if (dir == "right") stream_focus = 1;
                else if (dir == "down") stream_focus = home_strip_n > 0 ? 3 : 2;
                else if (dir == "up") top_focus = 0;
            } else if (stream_focus == 1) {
                if (dir == "left") stream_focus = 0;
                else if (dir == "down") stream_focus = home_strip_n > 0 ? 3 : 2;
                else if (dir == "up") top_focus = 0;
            } else if (stream_focus == 3) {  // 0.9.0 R3: row 2 of Home, the recent games
                if (home_strip_n <= 0) stream_focus = 0;
                else if (dir == "left") strip_idx = std::max(0, strip_idx - 1);
                else if (dir == "right") strip_idx = std::min(home_strip_n - 1, strip_idx + 1);
                else if (dir == "up") stream_focus = 0;
                else if (dir == "down") stream_focus = 2;
            } else if (stream_focus == 2) {
                auto vis_apps = visible_dock_apps();
                if (dir == "up") stream_focus = home_strip_n > 0 ? 3 : 0;
                else if (dir == "left" && dock_idx > 0) --dock_idx;
                else if (dir == "right" && dock_idx + 1 < int(vis_apps.size())) ++dock_idx;
                if (dock_idx < dock_scroll) dock_scroll = dock_idx;
                if (dock_idx >= dock_scroll + m.dock_visible) dock_scroll = dock_idx - m.dock_visible + 1;
            }
        } else if (mode == ScreenMode::ARCADE_WHEEL) {
            int n = int(systems.size());
            if (wheel_btn == 0) {
                if (dir == "up") { wheel_idx = (wheel_idx - 1 + n) % n; anim_wheel_slide = -1.0f; }
                else if (dir == "down") { wheel_idx = (wheel_idx + 1) % n; anim_wheel_slide = 1.0f; }
                else if (dir == "left") wheel_btn = 1;
                else if (dir == "right") activate_select();
                else if (dir == "back") { mode = ScreenMode::STREAMING; }
            } else {
                if (dir == "right") wheel_btn = (wheel_btn == 1) ? 2 : 0;
                else if (dir == "left") wheel_btn = (wheel_btn == 2) ? 1 : 1;
                else if (dir == "up") top_focus = 1;
                else if (dir == "back") { mode = ScreenMode::STREAMING; }
            }
        } else if (mode == ScreenMode::ARCADE_GAMES) {
            auto g_list = games_for_system(st.games, systems[wheel_idx].key, rom_search);
            int max_vis = std::max(4, (width - m.margin * 2) / (car_tile_w + px(12)));
            if (dir == "back") {
                if (rom_search_active || !rom_search.empty()) {
                    rom_search_active = false;
                    rom_search.clear();
                    game_idx = 0;
                    game_scroll = 0;
                    return;
                }
                mode = ScreenMode::ARCADE_WHEEL;
                return;
            }
            // 0.9.0 (A#12): jump 10 (L1 / R1, PgUp / PgDn) and jump by letter (L2 / R2): the pad and the keys send these words.
            if (dir == "jump_next" || dir == "jump_prev" || dir == "letter_next" || dir == "letter_prev") {
                if (!g_list.empty() && !rom_search_active) {
                    std::vector<aegis::ArcadeGameItem> flat;
                    int to = game_idx;
                    if (dir == "jump_next") to = aegis::glist::jump_by(game_idx, 10, int(g_list.size()));
                    else if (dir == "jump_prev") to = aegis::glist::jump_by(game_idx, -10, int(g_list.size()));
                    else {
                        for (size_t gi = 0; gi < g_list.size(); ++gi) flat.push_back(g_list[gi]);
                        to = aegis::glist::jump_letter(flat, game_idx, dir == "letter_next");
                    }
                    game_idx = to;
                    game_scroll = std::clamp(game_idx - max_vis / 2, 0, std::max(0, int(g_list.size()) - max_vis));
                }
                return;
            }
            if (game_focus == 3) {
                if (dir == "up") game_focus = 0;
                else if (dir == "left" && game_idx > 0) --game_idx;
                else if (dir == "right" && game_idx + 1 < int(g_list.size())) ++game_idx;
                if (game_idx < game_scroll) game_scroll = game_idx;
                if (game_idx >= game_scroll + max_vis) game_scroll = game_idx - max_vis + 1;
            } else if (game_focus == 4) {
                if (dir == "right") game_focus = 5;
                else if (dir == "down") game_focus = 0;
                else if (dir == "up") top_focus = 1;
            } else if (game_focus == 5) {
                if (dir == "left") game_focus = 4;
                else if (dir == "right") game_focus = 6;
                else if (dir == "down") game_focus = 0;
                else if (dir == "up") top_focus = 1;
            } else if (game_focus == 6 || game_focus == 7) {  // the order and the filter chips
                if (dir == "left") game_focus = game_focus - 1;
                else if (dir == "right" && game_focus == 6) game_focus = 7;
                else if (dir == "down") game_focus = 0;
                else if (dir == "up") top_focus = 1;
            } else {
                const bool hist_list = g_list.empty() && systems[wheel_idx].key == kSearchKey && rom_search.empty() && !g_search_hist.empty() && game_focus == 0;
                if (hist_list && dir == "up" && hist_pick > 0) --hist_pick;
                else if (hist_list && dir == "down" && hist_pick + 1 < int(g_search_hist.size())) ++hist_pick;
                else if (dir == "up") game_focus = (game_focus > 0) ? game_focus - 1 : 4;
                else if (dir == "down") game_focus = (game_focus < 2) ? game_focus + 1 : 3;
            }
        } else if (mode == ScreenMode::ALL_APPS) {
            int cols = (width >= 1200) ? 5 : 4;
            int n = int(st.apps.size()) + 1;   // the last tile is the "Agregar apps de streaming" button
            if (dir == "back") { mode = ScreenMode::STREAMING; return; }
            if (dir == "left" && all_apps_idx > 0) --all_apps_idx;
            else if (dir == "right" && all_apps_idx + 1 < n) ++all_apps_idx;
            else if (dir == "down" && all_apps_idx + cols < n) all_apps_idx += cols;
            else if (dir == "up") {
                if (all_apps_idx >= cols) all_apps_idx -= cols;
                else top_focus = 2;
            }
        }
    };

    auto focus_hit = [&](const HitZone& hz, bool is_click) -> bool {
        top_focus = -1;
        switch (hz.kind) {
            case HZ_TOP:
                top_focus = hz.a;
                return is_click;
            case HZ_STREAM_CTA:
                stream_focus = hz.a;
                return is_click;
            case HZ_HOME_TILE:
                stream_focus = 3;
                strip_idx = hz.a;
                return is_click;
            case HZ_DOCK:
                stream_focus = 2;
                dock_idx = hz.a;
                return is_click;
            case HZ_WHEEL_BTN:
                wheel_btn = hz.a;
                return is_click;
            case HZ_WHEEL_ROW: {
                bool was_active = (wheel_idx == hz.a && wheel_btn == 0);
                wheel_idx = hz.a;
                wheel_btn = 0;
                return is_click && was_active;
            }
            case HZ_GAME_BTN:
                if (hz.a >= 100) { hist_pick = hz.a - 100; game_focus = 0; }  // a line of the last searches
                else game_focus = hz.a;
                return is_click;
            case HZ_GAME_CARD:
                game_focus = 3;
                game_idx = hz.a;
                return is_click;
            case HZ_ALL_APP:
                all_apps_idx = hz.a;
                return is_click;
            case HZ_SET_CAT:
                set_cat = std::clamp(hz.a, 0, kSettingsCatCount - 1);
                set_focus = 0;
                settings_idx = 0;
                return false;
            case HZ_SETTINGS:
                set_focus = 1;
                settings_idx = hz.a;
                return is_click;
            case HZ_INSTALLER:
                if (install_idx != hz.a) install_confirm = false;
                install_idx = hz.a;
                return is_click;
            case HZ_CUSTOM:
                custom_idx = hz.a;
                return is_click;
            case HZ_HW_TAB:
                hw_tab = hz.a;
                hw_idx = -1;
                return false;
            case HZ_HW_ROW:
                hw_idx = hz.a;
                return is_click;
            case HZ_QUICK:
                quick_idx = hz.a;
                return is_click;
            case HZ_PADS:
                pads_ui.set_focus(hz.a);
                return is_click && !pads_ui.capturing();
            case HZ_BACKUP:
                backup_ui.set_focus(hz.a);
                return is_click && !backup_ui.working();
            case HZ_UPDATE:
                update_ui.set_focus(hz.a);
                return is_click && !update_ui.working();
            case HZ_CHOICE:
                if (aegis::ChoiceList* ch = active_choice()) ch->idx = std::clamp(hz.a, 0, int(ch->labels.size()) - 1);
                return is_click;
            case HZ_ADV:
                if (adv_page) adv_page->set_focus(hz.a);
                return is_click && adv_page && !adv_page->busy;
            case HZ_EXP_VOL:
                exp_focus = 0;
                exp_vol_idx = hz.a;
                return is_click;
            case HZ_EXP_ROW:
                exp_focus = 1;
                exp_row = hz.a;
                return is_click;
            case HZ_EXP_DEST:
                exp_focus = 2;
                return is_click;
            case HZ_EXP_IMPORT:
                exp_focus = 3;
                return is_click;
            case HZ_EXP_SCRAPE:
                exp_focus = 4;
                return is_click;
            case HZ_EXP_BIOS:
                exp_focus = 5;
                return is_click;
            case HZ_EXP_ASSIGN:
                exp_focus = 6;
                return is_click;
            case HZ_CTX_ROW:
                if (ctx_idx != hz.a) ctx_confirm_del = false;
                ctx_idx = hz.a;
                return is_click;
            case HZ_WIZ_BTN:
                wiz_btn = hz.a;
                return is_click;
            case HZ_FIT_BTN:  // 0.9.0 (A#7): 0 = less, 1 = more, 2 = save
                if (is_click) {
                    if (hz.a == 0) fit_pct = aegis::fit::step_pct(fit_pct, -1);
                    else if (hz.a == 1) fit_pct = aegis::fit::step_pct(fit_pct, 1);
                    else fit_close(true);
                }
                return false;
            case HZ_PEND_BTN:
                pend_btn = hz.a;
                return is_click;
            case HZ_DISP_BTN:
                disp_btn = hz.a;
                return is_click;
            case HZ_OSK_KEY:
                osk_row = hz.a / 16;
                osk_col = hz.a % 16;
                return is_click;
            case HZ_OSK_TOGGLE:
                if (is_click) { osk_open = !osk_open; osk_row = 1; osk_col = 0; }
                return false;
            default:
                return false;
        }
    };

    auto find_hit = [&](int x, int y) -> const HitZone* {
        for (auto it = hit_zones.rbegin(); it != hit_zones.rend(); ++it) {
            if (x >= it->r.x && x < it->r.x + it->r.w && y >= it->r.y && y < it->r.y + it->r.h) {
                return &(*it);
            }
        }
        return nullptr;
    };

    auto next_fit_check = std::chrono::steady_clock::now() + std::chrono::seconds(4);
    while (running) {
        // 0.8.5: if the screen mode changes after start (Ajustes > resolucion, a cable plugged in), the window follows it.
        if (!windowed && std::chrono::steady_clock::now() >= next_fit_check) {
            next_fit_check = std::chrono::steady_clock::now() + std::chrono::seconds(4);
            aegis::dfit::XrInfo xi;
            aegis::dfit::Fit nf = fit_display(&xi, false);
            if (nf.ok && nf.need_fix && !nf.fix_args.empty()) {
                std::fprintf(stderr, "aegis-ui: X screen is not the panel mode, fixing: %s\n", nf.fix_args.c_str());
                nf = fit_display(&xi, true);
            }
            if (nf.ok && (nf.w != width || nf.h != height)) {
                std::fprintf(stderr, "aegis-ui: screen mode changed to %dx%d, window was %dx%d\n", nf.w, nf.h, width, height);
                SDL_SetWindowSize(win, nf.w, nf.h);
                SDL_SetWindowPosition(win, nf.x, nf.y);
                SDL_GetRendererOutputSize(ren, &width, &height);
                rebuild_ui_resources(true);
                dirty = true;
            }
        }
        bool typing_active = ((modal == ModalKind::HARDWARE && hw_wifi_prompt) || (modal == ModalKind::CUSTOMIZE && cust_stage > 0) || (modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && rom_search_active));
        // One pad button, from a game controller (SDL button numbers, same on every brand) or a raw joystick.
        // 0.8.1: the question box ("Apagar el equipo?" from the power key, or "Cerrar ...?" from Alt+F4 / Ctrl+Q).
        auto ask_open = [&]() { return key_ask != aegis::keymap::Ask::NONE || power_key.showing; };
        auto answer_ask = [&](bool yes, const char* by) {
            dirty = true;
            std::fprintf(stderr, "aegis-ui: question answered %s by %s\n", yes ? "yes" : "no", by);  // 0.8.2
            std::fflush(stderr);
            const bool power_q = power_key.showing || key_ask == aegis::keymap::Ask::POWER;
            if (power_q) {
                if (yes) {
                    shut_scr.start(aegis::advui::ShutScreen::What::POWEROFF, std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count());
                    query_unix_socket(sock_path, power_key.yes());
                } else if (power_key.showing) {
                    power_key.no(quiet_env);
                }
            } else if (yes) {
                if (st.arcade_active) query_unix_socket(sock_path, R"({"cmd":"arcade_stop"})");
                else if (st.app_active) query_unix_socket(sock_path, R"({"cmd":"stop_active"})");
                modal = ModalKind::NONE;
            }
            key_ask = aegis::keymap::Ask::NONE;
        };
        // 0.9.0 R4: where LB / RB act on the screen that is open (the hint bar shows the same word).
        auto pad_ctx = [&]() -> aegis::padnav::Ctx {
            using C = aegis::padnav::Ctx;
            if (modal == ModalKind::SETTINGS) return C::SETTINGS;
            if (modal == ModalKind::HARDWARE) return hw_wifi_prompt ? C::NONE : C::TABS;
            if (modal == ModalKind::ROM_EXPLORER || modal == ModalKind::INSTALLER || (modal == ModalKind::CUSTOMIZE && cust_stage == 0)) return C::LIST;
            if (modal != ModalKind::NONE || top_focus >= 0) return C::NONE;
            if (mode == ScreenMode::ARCADE_GAMES) return rom_search_active ? C::NONE : C::GAMES;
            if (mode == ScreenMode::ARCADE_WHEEL || mode == ScreenMode::ALL_APPS) return C::LIST;
            return C::NONE;
        };
        // 0.9.0 R4: OK is also the click. Cursor visible over something clickable: click there (and keep the cursor).
        // Cursor hidden: accept the marked row.
        auto ok_press = [&]() {
            if (!(typing_active && !osk_open) && cursor_was_vis) {
                const HitZone* hz = find_hit(cursor_x, cursor_y);
                if (aegis::padnav::ok_action(true, hz != nullptr) == aegis::padnav::OkAct::CLICK_CURSOR) {
                    if (focus_hit(*hz, true)) activate_select();
                    dirty = true;
                    return;
                }
            }
            activate_select();
        };
        auto on_pad_button = [&](int b, aegis::PadFamily fam, bool is_dpad) {
            dirty = true;
            if (!pad_in_use || active_family != fam) { pad_in_use = true; active_family = fam; }
                mouse_last = false;
            if (ask_open()) {  // Accept = yes, any other button = no
                if (!is_dpad) answer_ask(b == st.pad_accept, "pad");
                return;
            }
            if (modal == ModalKind::PAD_WIZARD) {
                padw_capture(b);
                return;
            }
            if (modal == ModalKind::PADS && pads_ui.capturing()) return;  // the mapping wizard reads raw joystick events
            if (modal == ModalKind::HEALTH || modal == ModalKind::HELP) {
                modal = ModalKind::NONE;  // reading screens: any button closes them
                return;
            }
            if (b != st.pad_accept) cur_rule.on_nav();  // 0.9.0 R4: any navigation press hides the virtual cursor; OK (A) does not
            if (is_dpad) {
                const long long dms = std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count();
                const int dd = b == SDL_CONTROLLER_BUTTON_DPAD_UP ? 0 : b == SDL_CONTROLLER_BUTTON_DPAD_DOWN ? 1 :
                               b == SDL_CONTROLLER_BUTTON_DPAD_LEFT ? 2 : 3;
                handle_nav(dpad_rep.press(dd, dms));  // moves now; dpad_rep.tick() repeats while held
            } else if (b == st.pad_accept) {
                ok_press();
            } else if (b == st.pad_back) {
                handle_nav("back");
            } else if (modal == ModalKind::NONE && top_focus < 0 && mode == ScreenMode::ARCADE_GAMES && !osk_open && !rom_search_active &&
                       (b == SDL_CONTROLLER_BUTTON_LEFTSHOULDER || b == SDL_CONTROLLER_BUTTON_RIGHTSHOULDER) && b != st.pad_mode && b != st.pad_menu) {
                handle_nav(b == SDL_CONTROLLER_BUTTON_RIGHTSHOULDER ? "jump_next" : "jump_prev");  // 0.9.0 (A#12): L1 / R1 = jump 10
            } else if ((b == SDL_CONTROLLER_BUTTON_LEFTSHOULDER || b == SDL_CONTROLLER_BUTTON_RIGHTSHOULDER) && b != st.pad_mode && b != st.pad_menu && !osk_open) {
                const std::string pw = aegis::padnav::shoulder_word(pad_ctx(), b == SDL_CONTROLLER_BUTTON_RIGHTSHOULDER);  // 0.9.0 R4: LB / RB = page or tab
                if (!pw.empty()) handle_nav(pw);
            } else if (b == SDL_CONTROLLER_BUTTON_BACK && fam != aegis::PadFamily::GENERIC && b != st.pad_mode && b != st.pad_menu &&
                       !st.arcade_active && !st.app_active && !osk_open && (modal == ModalKind::NONE || modal == ModalKind::QUICK_DOCK)) {
                // 0.9.0 R4-b: only from the plain screens, so closing Help never loses a category, folder, disk or wizard step
                modal = ModalKind::HELP;  // 0.9.0 R4: Select = Help, from every screen
            } else if (b == st.pad_mode && modal == ModalKind::NONE && (mode == ScreenMode::ARCADE_WHEEL || mode == ScreenMode::ARCADE_GAMES) && !osk_open && !rom_search_active) {
                open_global_search();  // 0.9.0 (A#14): in Arcade the mode button (Y) opens the search; Back goes to Streaming
            } else if (b == st.pad_mode) {
                mode = (mode == ScreenMode::STREAMING) ? ScreenMode::ARCADE_WHEEL : ScreenMode::STREAMING;
            } else if (b == st.pad_menu || (!st.pad_custom && fam == aegis::PadFamily::GENERIC && b == 7)) {
                modal = (modal == ModalKind::QUICK_DOCK) ? ModalKind::NONE : ModalKind::QUICK_DOCK;
            } else if (b == SDL_CONTROLLER_BUTTON_GUIDE && fam != aegis::PadFamily::GENERIC && !st.arcade_active) {
                // Guide button on the TV: the Quick Menu (screen size lives there). Inside a game it does nothing:
                // leave a game with Select + Start or by holding Start 2 s (see Help).
                if (modal == ModalKind::NONE || modal == ModalKind::QUICK_DOCK) {
                    modal = (modal == ModalKind::QUICK_DOCK) ? ModalKind::NONE : ModalKind::QUICK_DOCK;
                    quick_idx = 0;
                }
            }
        };
        auto on_pad_stick = [&](int axis, int value, aegis::PadFamily fam) {
            if (modal == ModalKind::PAD_WIZARD) return;
            if (modal == ModalKind::PADS && pads_ui.capturing()) return;
            long long ms = std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count();
            std::string d = stick.axis(axis, value, ms);
            if (!d.empty()) {
                if (!pad_in_use || active_family != fam) { pad_in_use = true; active_family = fam; }
                mouse_last = false;
                dirty = true;
                cur_rule.on_nav();  // 0.9.0 R4
                handle_nav(d);
            }
        };
        if (modal == ModalKind::SETUP_WIZARD && wiz_step == 0 && !fit_asked_first && aegis::wiz::opens_fit_first(st.setup_done, st.ui_overscan > 0)) {
            fit_asked_first = true;  // 0.9.0 (A#7): the first start opens the screen test before anything else
            fit_open(true);
        }
        SDL_Event ev;
        while (SDL_PollEvent(&ev)) {
            {
                // Real user input resets the idle clock and wakes a blank screen. Stick drift (small values) does not count.
                bool user_input =
                    ev.type == SDL_KEYDOWN || ev.type == SDL_MOUSEBUTTONDOWN || ev.type == SDL_MOUSEWHEEL ||
                    ev.type == SDL_MOUSEMOTION || ev.type == SDL_JOYBUTTONDOWN || ev.type == SDL_JOYHATMOTION ||
                    ev.type == SDL_CONTROLLERBUTTONDOWN || ev.type == SDL_FINGERDOWN ||
                    (ev.type == SDL_JOYAXISMOTION && std::abs(int(ev.jaxis.value)) > 12000) ||
                    (ev.type == SDL_CONTROLLERAXISMOTION && std::abs(int(ev.caxis.value)) > 12000);
                // A real button press (not mouse motion or stick drift) removes the small PIN-off strip.
                if (ev.type == SDL_KEYDOWN || ev.type == SDL_MOUSEBUTTONDOWN || ev.type == SDL_JOYBUTTONDOWN ||
                    ev.type == SDL_CONTROLLERBUTTONDOWN || ev.type == SDL_FINGERDOWN) {
                    pin_banner_dismissed = true;
                }
                if (user_input) {
                    last_input_ts = std::chrono::steady_clock::now();
                    // Wave 7: a button press while "the PC turns off in N s" shows only cancels it.
                    if (power_cd.active && (ev.type == SDL_KEYDOWN || ev.type == SDL_MOUSEBUTTONDOWN || ev.type == SDL_JOYBUTTONDOWN ||
                                            ev.type == SDL_CONTROLLERBUTTONDOWN || ev.type == SDL_FINGERDOWN || ev.type == SDL_JOYHATMOTION ||
                                            (ev.type == SDL_JOYAXISMOTION && std::abs(int(ev.jaxis.value)) > 12000) ||
                                            (ev.type == SDL_CONTROLLERAXISMOTION && std::abs(int(ev.caxis.value)) > 12000))) {
                        power_cd.cancel(backup_env);
                        // M-3: this first press also wakes a screen that was off; it does nothing else.
                        if (screen_blank) {
                            screen_blank = false;
                            sh_quiet("xset dpms force on >/dev/null 2>&1");
                        }
                        set_toast("Apagado cancelado");
                        dirty = true;
                        continue;
                    }
                    if (screen_blank) {
                        screen_blank = false;
                        dirty = true;
                        sh_quiet("xset dpms force on >/dev/null 2>&1");
                    }
                }
            }
            if (ev.type == SDL_QUIT) {
                running = false;
            } else if (ev.type == SDL_MOUSEMOTION) {
                cursor_x = std::clamp(ev.motion.x, 0, std::max(0, width - 1));
                cursor_y = std::clamp(ev.motion.y, 0, std::max(0, height - 1));
                cursor_ever_moved = true;
                last_cursor_ts = std::chrono::steady_clock::now();
                cur_rule.on_move();  // 0.9.0 R4: only a real move (mouse, touchpad, gyro) brings the cursor back
                if (!mouse_last) { mouse_last = true; pad_in_use = false; }  // 0.9.0 (A#8): the bar follows the last device
                if (const HitZone* hz = find_hit(cursor_x, cursor_y)) {
                    focus_hit(*hz, false);
                }
                dirty = true;
            } else if (ev.type == SDL_MOUSEBUTTONDOWN) {
                cursor_x = std::clamp(ev.button.x, 0, std::max(0, width - 1));
                cursor_y = std::clamp(ev.button.y, 0, std::max(0, height - 1));
                cursor_ever_moved = true;
                last_cursor_ts = std::chrono::steady_clock::now();
                mouse_last = true; pad_in_use = false;
                dirty = true;
                if (ask_open()) {  // a click answers the question: left = yes, right = no
                    answer_ask(ev.button.button == SDL_BUTTON_LEFT, "mouse");
                } else if (ev.button.button == SDL_BUTTON_RIGHT) {
                    handle_nav("back");
                } else if (ev.button.button == SDL_BUTTON_LEFT) {
                    cursor_down = true;
                    if (const HitZone* hz = find_hit(cursor_x, cursor_y)) {
                        if (focus_hit(*hz, true)) activate_select();
                    }
                }
            } else if (ev.type == SDL_MOUSEBUTTONUP) {
                if (ev.button.button == SDL_BUTTON_LEFT) {
                    cursor_down = false;
                    dirty = true;
                }
            } else if (ev.type == SDL_MOUSEWHEEL) {
                if (ev.wheel.y > 0) handle_nav(mode == ScreenMode::STREAMING && modal == ModalKind::NONE ? "left" : "up");
                else if (ev.wheel.y < 0) handle_nav(mode == ScreenMode::STREAMING && modal == ModalKind::NONE ? "right" : "down");
            } else if (ev.type == SDL_TEXTINPUT && typing_active) {
                dirty = true;
                if (modal == ModalKind::CUSTOMIZE) {
                    if (cust_stage == 1 && cust_url.size() < 96) cust_url += ev.text.text;
                    else if (cust_stage == 2 && cust_name.size() < 32) cust_name += ev.text.text;
                } else if (modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && rom_search_active) {
                    if (rom_search.size() < 40) {
                        rom_search += ev.text.text;
                        game_idx = 0;
                        game_scroll = 0;
                    }
                } else if (hw_hidden && hw_hidden_stage == 1) {
                    if (hw_wifi_ssid.size() < 32) hw_wifi_ssid += ev.text.text;
                } else if (hw_wifi_psk.size() < 63) {
                    hw_wifi_psk += ev.text.text;
                }
            } else if (ev.type == SDL_TEXTINPUT && !typing_active && modal == ModalKind::NONE && (mode == ScreenMode::ARCADE_WHEEL || mode == ScreenMode::ARCADE_GAMES) &&
                       std::string(ev.text.text) == "/") {
                open_global_search();  // 0.9.0 (A#14): "/" on any keyboard layout
            } else if (ev.type == SDL_KEYDOWN) {
                SDL_Keycode k = ev.key.keysym.sym;
                if (pad_in_use || mouse_last || !kbd_seen) { dirty = true; }
                pad_in_use = false; mouse_last = false; kbd_seen = true;
                // 0.8.1: the keyboard map (keymap.hpp, list in docs/GUIA.md). Key::NONE keeps the old chain below.
                namespace km = aegis::keymap;
                const SDL_Keymod km_mods = SDL_Keymod(ev.key.keysym.mod);
                const km::Key kk = km::map_key(int(k), ((km_mods & KMOD_SHIFT) ? km::MOD_SHIFT : 0) | ((km_mods & KMOD_CTRL) ? km::MOD_CTRL : 0) |
                                                       ((km_mods & KMOD_ALT) ? km::MOD_ALT : 0), typing_active);
                bool km_done = true;
                // 0.9.0 R4: every navigation key hides the virtual cursor; Enter / Space (OK) and typing do not.
                if (kk != km::Key::ACCEPT && kk != km::Key::VOL_UP && kk != km::Key::VOL_DOWN && kk != km::Key::VOL_MUTE && kk != km::Key::POWER &&
                    (kk != km::Key::NONE || !typing_active)) cur_rule.on_nav();
                if (typing_active && aegis::padnav::is_paste(int(k), ((km_mods & KMOD_SHIFT) ? aegis::padnav::MOD_SHIFT : 0) | ((km_mods & KMOD_CTRL) ? aegis::padnav::MOD_CTRL : 0))) {
                    // 0.9.0 R4: Ctrl+V / Shift+Insert paste into the open text field (search, Wi-Fi, URL, name)
                    std::string* pbuf = nullptr;
                    size_t pmax = 0;
                    if (active_text_field(&pbuf, &pmax) && pbuf) {
                        char* clip = SDL_GetClipboardText();
                        const bool is_psk = (modal == ModalKind::HARDWARE && !(hw_hidden && hw_hidden_stage == 1));  // a Wi-Fi password keeps its spaces
                        const std::string add = aegis::padnav::paste_text(clip ? clip : "", pbuf->size(), pmax, !is_psk);
                        const bool clip_had_text = !aegis::padnav::paste_text(clip ? clip : "", 0, pmax, !is_psk).empty();
                        if (clip) SDL_free(clip);
                        if (!add.empty()) {
                            *pbuf += add;
                            if (pbuf == &rom_search) { game_idx = 0; game_scroll = 0; }
                        } else {
                            // 0.9.0 R4-b: say the true reason (the clipboard has text but the field has no room left)
                            set_toast((clip_had_text) ? "El campo esta lleno" : "No hay texto para pegar");
                        }
                    }
                    dirty = true;
                } else if (ask_open()) {
                    // 0.8.2: a key the map does not know (NONE) does not answer. The power button also reaches X
                    // as a key that SDL may not name (no SDLK_POWER): in 0.8.1 that closed the question as "No".
                    const bool power_scan = ev.key.keysym.scancode == SDL_SCANCODE_POWER;
                    std::fprintf(stderr, "aegis-ui: key %d (scancode %d) while asking\n", int(k), int(ev.key.keysym.scancode));
                    const km::AskResult ar = km::ask_answer(power_scan ? km::Key::POWER : kk);
                    if (ar.close) answer_ask(ar.yes, "key");
                } else if ((kk == km::Key::POWER || ev.key.keysym.scancode == SDL_SCANCODE_POWER) && power_key.reads_button()) {
                    // 0.8.2: aegisd reads this same press and the question comes from it (power_key)
                } else if (kk == km::Key::START) {
                    dirty = true;
                    modal = ModalKind::NONE;
                    osk_open = false;
                    rom_search_active = false;
                    mode = ScreenMode::STREAMING;
                    top_focus = 0;
                } else if (kk == km::Key::POWER) {
                    dirty = true;
                    key_ask = km::Ask::POWER;
                } else if (kk == km::Key::CLOSE_APP) {
                    dirty = true;
                    if (st.arcade_active || st.app_active) key_ask = km::Ask::CLOSE_APP;
                    else set_toast("No hay ninguna app ni juego abierto");
                } else if (kk == km::Key::VOL_UP || kk == km::Key::VOL_DOWN) {
                    query_unix_socket(sock_path, "{\"cmd\":\"hw_audio_volume\",\"percent\":" + std::to_string(km::volume_after(st.audio_vol_pct, kk)) + "}");
                    st = fetch_status(sock_path);
                    set_toast("Volumen: " + std::to_string(st.audio_vol_pct) + "%");
                    dirty = true;
                } else if (kk == km::Key::VOL_MUTE) {
                    query_unix_socket(sock_path, std::string("{\"cmd\":\"hw_audio_mute\",\"mute\":") + (st.audio_muted ? "false" : "true") + "}");
                    st = fetch_status(sock_path);
                    set_toast(st.audio_muted ? "Sonido silenciado" : "Sonido activado");
                    dirty = true;
                } else if (kk == km::Key::FOCUS_NEXT || kk == km::Key::FOCUS_PREV) {
                    const bool nxt = kk == km::Key::FOCUS_NEXT;
                    handle_nav(modal == ModalKind::NONE ? (nxt ? "right" : "left") : (nxt ? "down" : "up"));
                } else if ((kk == km::Key::PAGE_UP || kk == km::Key::PAGE_DOWN) && modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && !osk_open && !rom_search_active) {
                    handle_nav(kk == km::Key::PAGE_DOWN ? "jump_next" : "jump_prev");  // 0.9.0 (A#12): jump 10 games
                } else if (kk == km::Key::PAGE_UP || kk == km::Key::PAGE_DOWN) {
                    for (int i = 0; i < 5; ++i) handle_nav(kk == km::Key::PAGE_DOWN ? "down" : "up");
                } else if ((kk == km::Key::FIRST || kk == km::Key::LAST) && modal == ModalKind::SETTINGS && set_focus == 1) {
                    const int n = aegis::smenu::row_count(set_cat);
                    settings_idx = (kk == km::Key::FIRST) ? 0 : n - 1;
                    if (aegis::smenu::skipped(set_cat, settings_idx, install_row.hidden()))
                        settings_idx = aegis::smenu::step_row(set_cat, settings_idx, (kk == km::Key::FIRST) ? 1 : -1, install_row.hidden());
                    dirty = true;
                } else {
                    // shortcut: Inicio / Fin only jump in Ajustes; the other lists wrap around and have no index here.
                    km_done = false;
                }
                if (km_done) {
                    // handled by the keyboard map
                } else if (modal == ModalKind::HARDWARE && hw_wifi_prompt && k == SDLK_BACKSPACE) {
                    dirty = true;
                    std::string& bs = (hw_hidden && hw_hidden_stage == 1) ? hw_wifi_ssid : hw_wifi_psk;
                    if (!bs.empty()) bs.pop_back();
                } else if (modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && rom_search_active && k == SDLK_BACKSPACE) {
                    dirty = true;
                    if (!rom_search.empty()) {
                        rom_search.pop_back();
                        game_idx = 0;
                        game_scroll = 0;
                    }
                } else if (modal == ModalKind::CUSTOMIZE && cust_stage > 0 && k == SDLK_BACKSPACE) {
                    dirty = true;
                    if (cust_stage == 1 && !cust_url.empty()) cust_url.pop_back();
                    else if (cust_stage == 2 && !cust_name.empty()) cust_name.pop_back();
                } else if (k == SDLK_F2 && typing_active) {
                    dirty = true;
                    osk_open = !osk_open;
                    osk_row = 1; osk_col = 0;
                } else if (k == SDLK_F12) {
                    running = false;
                } else if (!typing_active && modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && !osk_open &&
                           (k == SDLK_LEFTBRACKET || k == SDLK_RIGHTBRACKET)) {
                    handle_nav(k == SDLK_RIGHTBRACKET ? "letter_next" : "letter_prev");  // 0.9.0 (A#12): jump by letter
                } else if (!typing_active && modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && (k == SDLK_F3 || k == SDLK_F4)) {
                    game_focus = (k == SDLK_F3) ? 6 : 7;  // 0.9.0 (A#12): F3 = order, F4 = filter
                    activate_select();
                } else if (k == SDLK_LEFT || (!typing_active && k == SDLK_a)) handle_nav("left");
                else if (k == SDLK_RIGHT || (!typing_active && k == SDLK_d)) handle_nav("right");
                else if (k == SDLK_UP || (!typing_active && k == SDLK_w)) handle_nav("up");
                else if (k == SDLK_DOWN || (!typing_active && k == SDLK_x)) handle_nav("down");
                else if (k == SDLK_RETURN || k == SDLK_KP_ENTER || (!typing_active && k == SDLK_SPACE)) ok_press();  // 0.9.0 R4: OK is also the click when the cursor is visible
                else if (k == SDLK_ESCAPE || (!typing_active && k == SDLK_BACKSPACE)) handle_nav("back");
                else if (k == SDLK_TAB && !typing_active) {
                    dirty = true;
                    modal = ModalKind::NONE;
                    mode = (mode == ScreenMode::STREAMING) ? ScreenMode::ARCADE_WHEEL : ScreenMode::STREAMING;
                } else if (k == SDLK_DELETE && modal == ModalKind::CUSTOMIZE && cust_stage == 0) {
                    int ai = custom_idx - kCustFixed;
                    if (ai >= 0 && ai < int(st.apps.size()) && st.apps[ai].custom) {
                        query_unix_socket(sock_path, "{\"cmd\":\"app_remove_custom\",\"id\":\"" + json_escape(st.apps[ai].id) + "\"}");
                        st = fetch_status(sock_path);
                        set_toast("Web App eliminada");
                        dirty = true;
                    }
                } else if (k == SDLK_s && !typing_active) {
                    dirty = true;
                    modal = (modal == ModalKind::SETTINGS) ? ModalKind::NONE : ModalKind::SETTINGS;
                    set_focus = 0;
                    settings_idx = 0;
                } else if (k == SDLK_m && !typing_active) {
                    dirty = true;
                    if (modal == ModalKind::NONE && !st.arcade_active && !st.app_active && open_context_for_current()) {
                        // Opened contextual game/app menu
                    } else {
                        modal = (modal == ModalKind::QUICK_DOCK) ? ModalKind::NONE : ModalKind::QUICK_DOCK;
                        quick_idx = 0;
                    }
                } else if (k == SDLK_F1 && !typing_active) {
                    dirty = true;
                    modal = (modal == ModalKind::QUICK_DOCK) ? ModalKind::NONE : ModalKind::QUICK_DOCK;
                    quick_idx = 0;
                }
            } else if (ev.type == SDL_WINDOWEVENT && ev.window.event == SDL_WINDOWEVENT_FOCUS_LOST) {
                dpad_rep.clear();  // 0.9.0 R4-b: a release that happens while another window has the focus never arrives
            } else if (ev.type == SDL_JOYDEVICEADDED) {
                // Pads plugged in after the start (USB, Bluetooth) work at once.
                int di = ev.jdevice.which;
                const char* raw_name = SDL_JoystickNameForIndex(di);
                bool virt = raw_name && std::strncmp(raw_name, "Aegis Virtual Pad", 17) == 0;
                bool booting = std::chrono::steady_clock::now() - start_ts < std::chrono::seconds(4);
                std::string nm = open_pad(di);
                if (!nm.empty() && !virt && !booting) set_toast("Mando conectado: " + nm);
                dirty = true;
            } else if (ev.type == SDL_JOYDEVICEREMOVED) {
                SDL_GameController* gc = SDL_GameControllerFromInstanceID(ev.jdevice.which);
                SDL_Joystick* js = SDL_JoystickFromInstanceID(ev.jdevice.which);
                const char* jn = gc ? SDL_GameControllerName(gc) : (js ? SDL_JoystickName(js) : nullptr);
                bool virt = jn && std::strncmp(jn, "Aegis Virtual Pad", 17) == 0;
                if (jn && !virt) set_toast(std::string("Mando desconectado: ") + jn);
                if (gc) SDL_GameControllerClose(gc);
                else if (js) SDL_JoystickClose(js);
                stick = aegis::StickNav{};
                dpad_rep.clear();
                dirty = true;
            } else if (ev.type == SDL_CONTROLLERBUTTONDOWN) {
                SDL_GameController* gc = SDL_GameControllerFromInstanceID(ev.cbutton.which);
                bool dp = ev.cbutton.button >= SDL_CONTROLLER_BUTTON_DPAD_UP && ev.cbutton.button <= SDL_CONTROLLER_BUTTON_DPAD_RIGHT;
                on_pad_button(ev.cbutton.button, gc ? pad_family_of(gc) : aegis::PadFamily::XBOX, dp);
            } else if (ev.type == SDL_CONTROLLERBUTTONUP) {
                if (ev.cbutton.button >= SDL_CONTROLLER_BUTTON_DPAD_UP && ev.cbutton.button <= SDL_CONTROLLER_BUTTON_DPAD_RIGHT) {
                    const int dd = ev.cbutton.button == SDL_CONTROLLER_BUTTON_DPAD_UP ? 0 : ev.cbutton.button == SDL_CONTROLLER_BUTTON_DPAD_DOWN ? 1 :
                                   ev.cbutton.button == SDL_CONTROLLER_BUTTON_DPAD_LEFT ? 2 : 3;
                    dpad_rep.release(dd, std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count());
                }
            } else if (ev.type == SDL_CONTROLLERAXISMOTION) {
                if ((ev.caxis.axis == SDL_CONTROLLER_AXIS_TRIGGERLEFT || ev.caxis.axis == SDL_CONTROLLER_AXIS_TRIGGERRIGHT) && modal == ModalKind::NONE &&
                    mode == ScreenMode::ARCADE_GAMES && !osk_open && !rom_search_active) {
                    // 0.9.0 (A#12): L2 / R2 = jump by letter. One jump per pull (it re-arms when the trigger is released).
                    const bool left_t = ev.caxis.axis == SDL_CONTROLLER_AXIS_TRIGGERLEFT;
                    bool& armed = left_t ? trig_l_armed : trig_r_armed;
                    if (ev.caxis.value > 16000 && armed) {
                        armed = false;
                        pad_in_use = true; mouse_last = false;
                        handle_nav(left_t ? "letter_prev" : "letter_next");
                    } else if (ev.caxis.value < 6000) {
                        armed = true;
                    }
                }
                if (ev.caxis.axis == SDL_CONTROLLER_AXIS_LEFTX || ev.caxis.axis == SDL_CONTROLLER_AXIS_LEFTY) {
                    SDL_GameController* gc = SDL_GameControllerFromInstanceID(ev.caxis.which);
                    on_pad_stick(ev.caxis.axis == SDL_CONTROLLER_AXIS_LEFTX ? 0 : 1, ev.caxis.value, gc ? pad_family_of(gc) : aegis::PadFamily::XBOX);
                }
            } else if (ev.type == SDL_JOYAXISMOTION) {
                if (modal == ModalKind::PADS && pads_ui.capturing()) {
                    feed_pad_raw(ev.jaxis.which, aegis::padui::Raw::AXIS, ev.jaxis.axis, ev.jaxis.value);  // mapping wizard
                } else if (!SDL_GameControllerFromInstanceID(ev.jaxis.which) && (ev.jaxis.axis == 0 || ev.jaxis.axis == 1)) {
                    // Pads without a mapping: axes 0 and 1 are the left stick. Mapped pads report through the controller events.
                    on_pad_stick(ev.jaxis.axis, ev.jaxis.value, aegis::PadFamily::GENERIC);
                }
            } else if (ev.type == SDL_JOYBUTTONDOWN) {
                if (modal == ModalKind::PADS && pads_ui.capturing()) {
                    feed_pad_raw(ev.jbutton.which, aegis::padui::Raw::BUTTON, ev.jbutton.button, 0);
                } else if (!SDL_GameControllerFromInstanceID(ev.jbutton.which)) {
                    on_pad_button(ev.jbutton.button, aegis::PadFamily::GENERIC, false);
                }
            } else if (ev.type == SDL_JOYHATMOTION && modal == ModalKind::PADS && pads_ui.capturing()) {
                feed_pad_raw(ev.jhat.which, aegis::padui::Raw::HAT, ev.jhat.hat, ev.jhat.value);
            } else if (ev.type == SDL_JOYHATMOTION) {
                // Raw joystick d-pad only; a mapped pad sends its d-pad as controller buttons.
                if (!SDL_GameControllerFromInstanceID(ev.jhat.which) && modal != ModalKind::PAD_WIZARD) {
                    dirty = true;
                    pad_in_use = true;
                    active_family = aegis::PadFamily::GENERIC;
                    mouse_last = false;
                    // 0.9.0 R4: padnav maps SDL_HAT_UP / RIGHT / DOWN / LEFT (1, 2, 4, 8) and repeats while held
                    if (ev.jhat.value != 0) cur_rule.on_nav();
                    const std::string hd = dpad_rep.hat(ev.jhat.value, std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start_ts).count());
                    if (!hd.empty()) handle_nav(hd);
                }
            }
        }

        auto now = std::chrono::steady_clock::now();
        {
            // Stick held down: repeat the arrow. Pad wizard: give up after 20 s without a press.
            long long ms = std::chrono::duration_cast<std::chrono::milliseconds>(now - start_ts).count();
            std::string rd = stick.repeat(ms);
            if (dpad_rep.cur >= 0) {
                // 0.9.0 R4-b: never trust the "button up" event alone. Stop when a screen that ignores the d-pad is open, a game
                // or app runs, or the real button (controller) / hat (raw joystick) is no longer pressed on any pad.
                bool still_held = false;
                const int want_btn = dpad_rep.cur == 0 ? SDL_CONTROLLER_BUTTON_DPAD_UP : dpad_rep.cur == 1 ? SDL_CONTROLLER_BUTTON_DPAD_DOWN :
                                     dpad_rep.cur == 2 ? SDL_CONTROLLER_BUTTON_DPAD_LEFT : SDL_CONTROLLER_BUTTON_DPAD_RIGHT;
                const int want_hat = dpad_rep.cur == 0 ? SDL_HAT_UP : dpad_rep.cur == 1 ? SDL_HAT_DOWN : dpad_rep.cur == 2 ? SDL_HAT_LEFT : SDL_HAT_RIGHT;
                for (int pi = 0, pn = SDL_NumJoysticks(); pi < pn && !still_held; ++pi) {
                    const SDL_JoystickID jid = SDL_JoystickGetDeviceInstanceID(pi);
                    if (SDL_GameController* pgc = SDL_GameControllerFromInstanceID(jid)) {
                        still_held = SDL_GameControllerGetButton(pgc, SDL_GameControllerButton(want_btn)) != 0;
                    } else if (SDL_Joystick* pjs = SDL_JoystickFromInstanceID(jid)) {
                        still_held = SDL_JoystickNumHats(pjs) > 0 && (SDL_JoystickGetHat(pjs, 0) & want_hat) != 0;
                    }
                }
                if (!still_held || modal == ModalKind::PAD_WIZARD || (modal == ModalKind::PADS && pads_ui.capturing()) || st.arcade_active || st.app_active)
                    dpad_rep.clear();
            }
            if (rd.empty()) rd = dpad_rep.tick(ms);  // 0.9.0 R4: held d-pad button or hat
            if (!rd.empty() && modal != ModalKind::PAD_WIZARD && !(modal == ModalKind::PADS && pads_ui.capturing())) { dirty = true; handle_nav(rd); }
            if (modal == ModalKind::PADS && pads_ui.capturing()) {
                pads_ui.tick(ms, pads_env);  // time limits of the mapping steps
                if (ms / 250 != pads_last_tick) { pads_last_tick = ms / 250; dirty = true; }  // redraw the countdown
            }
            if (modal == ModalKind::BACKUP && backup_ui.working()) {
                backup_ui.tick(ms, backup_env);  // asks the daemon how far the job is (background lane)
                if (ms / 500 != backup_last_tick) { backup_last_tick = ms / 500; dirty = true; }  // redraw the bar
            }
            if (modal == ModalKind::UPDATE && update_ui.working()) {
                update_ui.tick(ms, backup_env);  // asks the daemon how far the update is (background lane)
                if (ms / 500 != update_last_tick) { update_last_tick = ms / 500; dirty = true; }  // redraw the bar
            }
            if (modal == ModalKind::ADV && adv_page && adv_page->working()) {
                adv_page->tick(ms, backup_env);  // 0.8.3: progress of an install that runs in the daemon
                if (ms / 500 != adv_last_tick) { adv_last_tick = ms / 500; dirty = true; }
            }
            if (modal == ModalKind::PAD_WIZARD && now > padw_until) {
                padw_step = 0;
                modal = ModalKind::SETTINGS;
                set_toast("Configuracion de botones cancelada");
                dirty = true;
            }
        }
        if (seconds > 0 && std::chrono::duration_cast<std::chrono::seconds>(now - start_ts).count() >= seconds) {
            break;
        }

        if (g_async.drain()) dirty = true;  // answers of background daemon calls (A2)

        std::vector<aegis::RemoteEventItem> polled_evs;
        bool has_bg_st = false;
        aegis::DaemonStatus next_st;
        {
            std::lock_guard<std::mutex> lk(bg_mu);
            if (!bg_events.empty()) {
                polled_evs.swap(bg_events);
            }
            if (bg_has_status) {
                next_st = std::move(bg_status);
                bg_has_status = false;
                has_bg_st = true;
            }
        }
        for (const auto& re : polled_evs) {
            dirty = true;
            if (re.type == "cursor") {
                if (re.value == "hide") cur_rule.on_nav();  // 0.9.0 R4: the phone pressed a navigation button or stopped the gyro
            } else if (re.type == "mode") {
                modal = ModalKind::NONE;
                top_focus = -1;
                if (re.value == "arcade") mode = ScreenMode::ARCADE_WHEEL;
                else if (re.value == "streaming") mode = ScreenMode::STREAMING;
                else if (re.value == "apps") mode = ScreenMode::ALL_APPS;
                else if (re.value == "settings") modal = ModalKind::SETTINGS;
            } else if (re.type == "launch" && re.value == "retroarch") {
                modal = ModalKind::NONE;
                top_focus = -1;
                mode = ScreenMode::ARCADE_WHEEL;
                has_bg_st = true;
                next_st = fetch_status(sock_path);
            } else if (re.type == "dock") {
                if (modal == ModalKind::NONE && !st.arcade_active && !st.app_active && open_context_for_current()) {
                    // Contextual menu opened via remote MENU key
                } else {
                    modal = (modal == ModalKind::QUICK_DOCK) ? ModalKind::NONE : ModalKind::QUICK_DOCK;
                    quick_idx = 0;
                }
            } else if (re.type == "home") {
                modal = ModalKind::NONE;
                has_bg_st = true;
                next_st = fetch_status(sock_path);
            }
        }

        if (has_bg_st) {
            // L-5: the daemon answered for the first time and the guide was never done: open it now.
            if (!wiz_seen_daemon && next_st.connected) {
                wiz_seen_daemon = true;
                if (!next_st.setup_done && modal == ModalKind::NONE) { modal = ModalKind::SETUP_WIZARD; wiz_step = 0; wiz_btn = 0; dirty = true; }
            }
            if (next_st.games.size() != st.games.size() ||
                next_st.arcade_active != st.arcade_active ||
                next_st.app_active != st.app_active ||
                next_st.pin != st.pin ||
                next_st.connected_count != st.connected_count ||
                next_st.favorites.size() != st.favorites.size() ||
                next_st.switch_hdmi_720p != st.switch_hdmi_720p ||
                next_st.audio_active_id != st.audio_active_id ||
                next_st.wifi_ssid != st.wifi_ssid ||
                next_st.eth_connected != st.eth_connected ||
                next_st.eth_ip != st.eth_ip ||
                next_st.bt_powered != st.bt_powered || next_st.bt_op_seq != st.bt_op_seq ||
                next_st.hw_gpu != st.hw_gpu ||
                next_st.limit_retro_fps != st.limit_retro_fps ||
                next_st.cursor_mode != st.cursor_mode ||
                next_st.cursor_speed != st.cursor_speed ||
                next_st.install_active != st.install_active ||
                next_st.install_done != st.install_done ||
                next_st.install_percent != st.install_percent ||
                next_st.install_step != st.install_step ||
                next_st.install_warning != st.install_warning ||
                next_st.apps.size() != st.apps.size() ||
                next_st.bg_streaming != st.bg_streaming ||
                next_st.bg_arcade != st.bg_arcade ||
                next_st.theme_key != st.theme_key ||
                next_st.show_qr_home != st.show_qr_home ||
                next_st.show_top_clock != st.show_top_clock ||
                next_st.show_app_tags != st.show_app_tags ||
                next_st.ui_scale_pct != st.ui_scale_pct ||
                next_st.setup_done != st.setup_done ||
                next_st.osk_mode != st.osk_mode ||
                next_st.arcade_scraping != st.arcade_scraping ||
                next_st.scrape_done != st.scrape_done ||
                next_st.scrape_downloaded != st.scrape_downloaded ||
                next_st.arcade_importing != st.arcade_importing || next_st.import_progress_json != st.import_progress_json ||
                next_st.arcade_import_done != st.arcade_import_done ||
                next_st.import_roms != st.import_roms ||
                next_st.pending.size() != st.pending.size() ||
                next_st.bg_per_system != st.bg_per_system ||
                next_st.system_backdrops_rev != st.system_backdrops_rev ||
                next_st.system_backdrops != st.system_backdrops ||
                next_st.require_pin != st.require_pin ||
                next_st.pin_enabled != st.pin_enabled || next_st.apk_url != st.apk_url ||
                next_st.apk_qr_bits != st.apk_qr_bits || next_st.pair_qr_bits != st.pair_qr_bits ||
                next_st.access_safe_pct != st.access_safe_pct || next_st.ui_overscan != st.ui_overscan || next_st.access_contrast != st.access_contrast ||
                next_st.access_thick != st.access_thick) {
                dirty = true;
            }
            if (st.arcade_importing && !next_st.arcade_importing && next_st.arcade_import_done) {
                if (!next_st.import_err.empty() && next_st.import_roms == 0) {
                    exp_summary = "Error al importar: " + next_st.import_err;
                    set_toast("Error en importacion");
                } else {
                    exp_summary = std::to_string(next_st.import_roms) + " ROMs, " + std::to_string(next_st.import_packs) + " packs, " + std::to_string(next_st.import_bios) + " BIOS -> " + next_st.import_target;
                    set_toast("Importados: " + std::to_string(next_st.import_roms) + " ROMs");
                }
            }
            if (!dirty && next_st.apps.size() == st.apps.size()) {
                for (size_t ai = 0; ai < next_st.apps.size(); ++ai) {
                    if (next_st.apps[ai].id != st.apps[ai].id || next_st.apps[ai].icon_path != st.apps[ai].icon_path || next_st.apps[ai].hidden != st.apps[ai].hidden) {
                        dirty = true;
                        break;
                    }
                }
            }
            if (!st.eth_connected && next_st.eth_connected) {
                set_toast("Cable Ethernet conectado (" + (next_st.eth_ip.empty() ? next_st.eth_iface : next_st.eth_ip) + ")");
            }
            st = std::move(next_st);
            sync_live_appearance();
            rebuild_systems();
            UiExtra ux;
            ux.install_hidden = install_row.hidden();
            ux.cursor_vis = cursor_was_vis;
            ux.power_ask = power_key.showing || key_ask == aegis::keymap::Ask::POWER;
            ux.shutting = shut_scr.on();
            ux.settings_idx = settings_idx;
        ux.set_cat = set_cat;
        if (aegis::ChoiceList* ch = active_choice()) { ux.choice_open = true; ux.choice_idx = ch->idx; ux.choice_count = int(ch->labels.size()); }
            write_ui_status(width, height, rinfo.name, mode, modal, st, ux);
        }

        // Safe mode (the daemon sees /tmp/aegis_safe_mode): explain what happened and offer the way out, once.
        if (!st.safe_mode) {
            safe_dismissed = false;
        } else if (modal == ModalKind::NONE && !safe_dismissed && !st.arcade_active && !st.app_active) {
            open_backup_screen(true);
        }
        // The new system version did not start well and GRUB went back: say so once, then clear the notice.
        if (st.update_state != "failed") {
            update_dismissed = false;
        } else if (modal == ModalKind::NONE && !update_dismissed && !st.arcade_active && !st.app_active && !st.safe_mode) {
            open_update_screen(true);
        }
        // 0.9.1: the check at power-on found a newer version: say it once (nothing is downloaded until the owner accepts).
        if (st.ua_present) {
            update_ui.set_auto(aegis::isoui::from_status(st));
            if (st.ua_newer && !ua_notified && !st.ua_latest.empty() && modal == ModalKind::NONE && !st.arcade_active && !st.app_active) {
                ua_notified = true;
                toast_msg = "Hay una version nueva: " + st.ua_latest;
                toast_until = std::chrono::steady_clock::now() + std::chrono::seconds(12);
                dirty = true;
            }
        }
        // A package waiting for approval opens its own confirmation screen (never while a game or app runs).
        if (modal == ModalKind::NONE && !st.arcade_active && !st.app_active && !st.pending.empty() &&
            st.pending[0].id != pend_dismissed_id) {
            pend_btn = 0;
            modal = ModalKind::PENDING;
            dirty = true;
        } else if (modal == ModalKind::PENDING && st.pending.empty()) {
            modal = ModalKind::NONE;
            dirty = true;
        }
        // Screen change waiting for "keep it?": follow the countdown and close when the daemon reverted by itself.
        if (modal == ModalKind::DISPLAY_CONFIRM) {
            if (now - disp_poll_at >= std::chrono::seconds(1)) {
                refresh_display();
                if (!disp.pending) {
                    set_toast("Se volvio a la configuracion anterior");
                    modal = ModalKind::SETTINGS;
                }
                dirty = true;
            }
        } else if (modal == ModalKind::SETTINGS && set_cat == 0 && now - disp_poll_at >= std::chrono::seconds(3)) {
            std::string before = disp.layout + std::to_string(display_connected_count());
            refresh_display();
            if (before != disp.layout + std::to_string(display_connected_count())) dirty = true;
        }

        bool child_running = (st.arcade_active || st.app_active) && (modal == ModalKind::NONE);
        // Phone remote events count as activity too.
        if (!polled_evs.empty()) {
            last_input_ts = now;
            if (power_cd.active) {  // a tap on the phone cancels the power-off notice too
                power_cd.cancel(backup_env);
                set_toast("Apagado cancelado");
                dirty = true;
            }
            if (screen_blank) {
                screen_blank = false;
                dirty = true;
                sh_quiet("xset dpms force on >/dev/null 2>&1");
            }
        }
        // Idle screen off (saves power on a box that stays on all night). Never while a game or app runs, never
        // during an install, and only when the user did not turn it off in the settings.
        if (!screen_blank && st.screen_off_min > 0 && !child_running && !st.install_active && !st.arcade_importing &&
            now - last_input_ts >= std::chrono::minutes(st.screen_off_min)) {
            screen_blank = true;
            sh_quiet("xset +dpms >/dev/null 2>&1; xset dpms force off >/dev/null 2>&1");
        }
        // Wave 7: turn the PC off after no use (power_set idle_off_min). The TV measures the idle time (it sees the pads
        // only while it is on screen), the daemon keeps the 60 s clock and the TV shows it. Never while a game or app
        // runs, an install, an import, a backup or an update works (the daemon refuses on its own too).
        {
            const long long now_ms = std::chrono::duration_cast<std::chrono::milliseconds>(now - start_ts).count();
            const bool busy_job = child_running || st.arcade_active || st.app_active || st.install_active || st.arcade_importing ||
                                  st.update_state != "idle" || update_ui.working() || backup_ui.working();
            // M-1: a game, an app or a long job is "use": the idle time counts from when it ended (the TV sees no
            // buttons while they run, so last_input_ts alone would be old when the game closes). The daemon also
            // says what is busy (blocked_by) and refuses to turn off.
            if (busy_job || power_cd.blocked_now()) power_busy_ts = now;
            const long long idle_ms = std::chrono::duration_cast<std::chrono::milliseconds>(now - std::max(last_input_ts, power_busy_ts)).count();
            const bool was_active = power_cd.active;
            power_cd.watch(now_ms, idle_ms, st.power_idle_off_min, !busy_job, backup_env);
            if (power_cd.active && !was_active && screen_blank) {  // M-3: the notice must be seen
                screen_blank = false;
                sh_quiet("xset dpms force on >/dev/null 2>&1");
            }
            if (power_cd.active != was_active || power_cd.active) dirty = true;
        }
        // Wave 7: the time zone and the 12 / 24 hour format come from the daemon (sys_time_get); TZ is set for the TV.
        {
            const long long tms = std::chrono::duration_cast<std::chrono::milliseconds>(now - start_ts).count();
            if (!install_row_loaded && st.connected && !install_row.busy) {
                install_row_loaded = true;
                install_row_at = tms;
                install_row.load(quiet_env);
            } else if (install_row_loaded && !install_row.known && !install_row.busy && tms - install_row_at > 30000) {
                install_row_loaded = false;  // no answer yet (daemon starting, or an old one): ask again
            }
            if (!time_loaded && st.connected) {
                time_loaded = true;
                time_load_at = tms;
                time_ctl.load(backup_env);
            } else if (time_loaded && !time_ctl.info.present && !time_ctl.busy && tms - time_load_at > 30000) {
                time_loaded = false;  // L-4: the first answer was lost or failed: ask again after 30 s
            }
        }
        if (time_ctl.changed) {
            time_ctl.changed = false;
            apply_tz();
        }
        bg_child_hint.store(child_running);
        bg_install_hint.store(st.install_active);
        bg_remote_hint.store(st.connected_count > 0);
        if (!child_running && win_hidden) {
            SDL_ShowWindow(win);
            SDL_RaiseWindow(win);
            SDL_SetWindowInputFocus(win);
            win_hidden = false;
            dirty = true;
        }

        const bool cursor_confirm = shut_scr.on() || power_key.showing || key_ask != aegis::keymap::Ask::NONE || power_cd.active;
        // 0.9.0 R4: a navigation press (pad, keys, or the phone: event cursor/hide) hides the cursor, also in "Siempre visible"
        bool cursor_vis = cur_rule.visible(aegis::keymap::cursor_visible(st.cursor_mode, cursor_ever_moved,
            std::chrono::duration_cast<std::chrono::milliseconds>(now - last_cursor_ts).count(), false), cursor_confirm);
        // 0.8.1: the power key question (aegisd power_key) and the fixed "Apagando..." screen.
        {
            const long long pk_ms = std::chrono::duration_cast<std::chrono::milliseconds>(now - start_ts).count();
            if (st.connected && !shut_scr.on() && !st.arcade_active && !st.app_active) power_key.watch(pk_ms, quiet_env);
            // the answers come later (quiet_env does not redraw): redraw only when what is shown changed
            const int pk_now = power_key.showing ? 1000 + power_key.seconds_left : (install_row.hidden() ? 1 : 0);
            if (pk_now != pk_drawn) { pk_drawn = pk_now; dirty = true; }
            if (power_cd.active && power_cd.seconds_left <= 1 && !shut_scr.on()) {
                shut_scr.start(aegis::advui::ShutScreen::What::POWEROFF, pk_ms);  // the idle countdown ends now
                dirty = true;
            }
            if (shut_scr.expired(pk_ms)) {
                set_toast("El equipo no se apago. Prueba otra vez.");
                dirty = true;
            }
        }
        if (cursor_vis != cursor_was_vis) {
            cursor_was_vis = cursor_vis;
            dirty = true;
        }
        // 0.9.0 R4-c M-3: tell aegisd when the cursor is shown or hidden (on change, and again after a reconnect), so the
        // phone's OK sends a click only while the cursor is really drawn.
        {
            static bool cs_known = false, cs_sent = false;
            static std::chrono::steady_clock::time_point cs_at{};
            if (!st.connected) {
                cs_known = false;
            } else if (!cs_known || cs_sent != cursor_vis || now - cs_at > std::chrono::seconds(20)) {  // R5 B-3: also every 20 s
                cs_known = true;
                cs_sent = cursor_vis;
                cs_at = now;
                g_async.post(std::string("{\"cmd\":\"cursor_state\",\"visible\":") + (cursor_vis ? "true}" : "false}"),
                             [](const std::string&) {});
            }
        }
        if (aegis::launch_error_due(st, launch_seen_seq, launch_seq_inited)) {
            notice_retry_app.clear();
            launch_panel_title = st.launch_title.empty() ? "No se pudo abrir el juego" : st.launch_title;
            launch_panel_msg = st.launch_msg;
            launch_panel_todo = st.launch_todo;
            launch_panel_until = now + std::chrono::seconds(launch_panel_todo.empty() ? 8 : 12);
        }
        // A web app whose browser closed by itself: the daemon says so with a title, what happened and what to do.
        if (aegis::app_launch_error_due(st, app_err_seen_seq, app_err_inited)) {
            aegis::app_err_text(st, launch_panel_title, launch_panel_msg);  // app_closed, widevine_missing, hdmi_720p_failed: the daemon writes the texts
            notice_retry_app = aegis::r3::notice_has_retry(st) ? st.app_err_app_id : std::string();
            launch_panel_todo = notice_retry_app.empty() ? std::string() : std::string("Aceptar: Reintentar  |  Volver: cerrar");
            launch_panel_until = now + std::chrono::seconds(aegis::r3::notice_seconds(st));
            last_app_name.clear();
            dirty = true;
        }
        // A browser or program that closes by itself right after it opened: say so (the TV is back on screen).
        // An up-to-date daemon (app_launch_error present) says it with the panel above, so this is the fallback.
        if (app_was_active && !st.app_active && !st.arcade_active && st.app_err_seq < 0 && now - last_app_launch < std::chrono::seconds(15) && !last_app_name.empty()) {
            set_toast("La app " + last_app_name + " se cerro sola. Que hacer: abrela otra vez; si se repite, revisa la red.");
            last_app_name.clear();
            dirty = true;
        }
        app_was_active = st.app_active;
        bool launch_vis = !launch_panel_title.empty() && now < launch_panel_until;
        if (launch_vis != launch_panel_was_vis) {
            launch_panel_was_vis = launch_vis;
            dirty = true;
        }
        pin_banner_vis = st.pin_known && !st.pin_enabled && !pin_banner_dismissed && modal == ModalKind::NONE &&
                         mode == ScreenMode::STREAMING && now - start_ts < std::chrono::seconds(60);
        if (pin_banner_vis != pin_banner_was_vis) {
            pin_banner_was_vis = pin_banner_vis;
            dirty = true;
        }
        bool toast_vis = !toast_msg.empty() && now < toast_until;
        if (toast_vis != toast_was_vis) {
            toast_was_vis = toast_vis;
            dirty = true;
        }

        std::time_t tt = std::time(nullptr);
        std::tm tm_now{};
        localtime_r(&tt, &tm_now);
        if (tm_now.tm_min != last_minute) {
            last_minute = tm_now.tm_min;
            dirty = true;
        }

        // Cuando hay un juego o app activo y no esta el Quick Dock, liberar texturas dinamicas y limpiar pantalla a #000000
        if (child_running) {
            if (!child_cleared) {
                cache.clear_dynamic();
                clear_sys_bg();  // a game is running: give the memory back
                SDL_SetRenderDrawColor(ren, 0, 0, 0, 255);
                SDL_RenderClear(ren);
                SDL_RenderPresent(ren);
                SDL_HideWindow(win);
                win_hidden = true;
                child_cleared = true;
            }
            SDL_Delay(150);
            continue;
        }
        child_cleared = false;

        // Animaciones exponenciales 60 Hz para modal, dock y rueda
        float target_modal = (modal != ModalKind::NONE) ? 1.0f : 0.0f;
        if (std::abs(target_modal - anim_modal_t) > 0.01f) {
            anim_modal_t += (target_modal - anim_modal_t) * 0.30f;
            dirty = true;
        } else {
            anim_modal_t = target_modal;
        }
        if (std::abs(float(dock_scroll) - anim_dock_scroll) > 0.01f) {
            anim_dock_scroll += (float(dock_scroll) - anim_dock_scroll) * 0.28f;
            dirty = true;
        } else {
            anim_dock_scroll = float(dock_scroll);
        }
        if (std::abs(anim_wheel_slide) > 0.01f) {
            anim_wheel_slide *= 0.72f;
            dirty = true;
        } else {
            anim_wheel_slide = 0.0f;
        }

        {
            // Per-console background: follow the wheel, but wait until it rests 300 ms on a console.
            bool arc_now = (mode == ScreenMode::ARCADE_WHEEL || mode == ScreenMode::ARCADE_GAMES);
            std::string want = (arc_now && st.bg_per_system && wheel_idx >= 0 && wheel_idx < int(systems.size()))
                                   ? systems[wheel_idx].key : std::string();
            if (want != sys_bg_wanted) {
                sys_bg_wanted = want;
                sys_bg_since = now;
            }
            if (sys_bg_shown != sys_bg_wanted &&
                (sys_bg_shown.empty() || sys_bg_wanted.empty() || now - sys_bg_since >= std::chrono::milliseconds(300))) {
                sys_bg_shown = sys_bg_wanted;
                dirty = true;
            }
        }
        if (ui_frames >= 10 && std::chrono::steady_clock::now() - ui_ok_at >= std::chrono::seconds(1)) {
            ui_ok_at = std::chrono::steady_clock::now();
            std::ofstream ok_file("/tmp/aegis_ui_ok", std::ios::trunc);
            ok_file << "ok\n";
        }
        if (!dirty) {
            // Idle: sleep until a real event (pad, key, mouse, daemon answer) or at most 50 ms, which keeps the
            // clock, toast and cursor timers on time. The event is put back so the normal loop handles it.
            // B P2-1: nothing changed, so wait for the next real timer (clock minute, toast, launch panel, console
            // background) with a 250 ms ceiling, not a fixed 50 ms (20 wakes a second for nothing).
            auto left_ms = [&](std::chrono::steady_clock::time_point t) {
                return int(std::chrono::duration_cast<std::chrono::milliseconds>(t - std::chrono::steady_clock::now()).count());
            };
            int wait_ms = 250;
            wait_ms = std::min(wait_ms, std::max(1, (60 - tm_now.tm_sec) * 1000));
            if (toast_vis) wait_ms = std::min(wait_ms, std::max(1, left_ms(toast_until)));
            if (launch_vis) wait_ms = std::min(wait_ms, std::max(1, left_ms(launch_panel_until)));
            if (sys_bg_shown != sys_bg_wanted) wait_ms = std::min(wait_ms, std::max(1, left_ms(sys_bg_since + std::chrono::milliseconds(300))));
            if (!stick.dir.empty()) wait_ms = 10;
            SDL_Event wake_ev;
            if (SDL_WaitEventTimeout(&wake_ev, wait_ms) && wake_ev.type != SDL_USEREVENT) SDL_PushEvent(&wake_ev);
            continue;
        }
        dirty = false;
        hit_zones.clear();
        const auto perf_t0 = std::chrono::steady_clock::now();  // 0.8.3: frame cost, see /tmp/aegis_ui_perf.log

        // LAYER 0: Atmospheric Backdrop
        bool in_arcade = (mode == ScreenMode::ARCADE_WHEEL || mode == ScreenMode::ARCADE_GAMES);
        {   // 0.9.0 (A#11): remember the last section (written only when it changes)
            static std::string saved_section;
            const std::string cur_section = in_arcade ? "arcade" : "streaming";
            if (cur_section != saved_section) { saved_section = cur_section; aegis::hub::save_section(aegis_file("ui_home.txt"), cur_section); }
        }
        SDL_Texture* cur_bg = in_arcade ? bg_arcade_tex : bg_stream_tex;
        if (in_arcade && st.bg_per_system && !sys_bg_shown.empty()) {
            if (SDL_Texture* sb = system_backdrop(sys_bg_shown)) cur_bg = sb;
        }
        if (mode == ScreenMode::ARCADE_GAMES && !soft_render) {
            auto g_list = games_for_system(st.games, systems[wheel_idx].key, rom_search);
            if (!g_list.empty() && game_idx < int(g_list.size())) {
                const auto& g = g_list[game_idx];
                std::string bd = !g.backdrop_path.empty() ? g.backdrop_path : g.cover_path;
                if (!bd.empty()) {
                    if (SDL_Texture* dyn = cache.get_game_backdrop(bd)) cur_bg = dyn;
                }
            }
        }
        SDL_SetRenderDrawColor(ren, 6, 9, 16, 255);
        SDL_RenderClear(ren);
        if (cur_bg) SDL_RenderCopy(ren, cur_bg, nullptr, nullptr);

        // Soft top-bar gradient fade pre-baked cleanly in 1 draw
        SDL_SetRenderDrawBlendMode(ren, SDL_BLENDMODE_BLEND);
        if (top_scrim_tex && !soft_render) {
            SDL_Rect scrim_dst{0, 0, width, m.top_y + m.pill_h + px(18)};
            SDL_RenderCopy(ren, top_scrim_tex, nullptr, &scrim_dst);
        }

        // LAYER 1: Floating Minimal Top Bar
        int bx = m.margin;
        if (logo_tex) {
            SDL_Rect ldst{bx, m.top_y + (m.pill_h - m.logo_h) / 2, logo_w, m.logo_h};
            SDL_RenderCopy(ren, logo_tex, nullptr, &ldst);
            bx += logo_w + px(10);
        }
        aegis::blit_text(ren, f_mid, "Aegis OS", aegis::TEXT, bx, m.top_y + px(8));

        int seg_x = bx + px(124);
        SDL_Rect r_stream{seg_x, m.top_y, m.pill_w, m.pill_h};
        SDL_Rect r_arcade{seg_x + m.pill_w + m.pill_gap, m.top_y, m.pill_w, m.pill_h};
        SDL_Texture* st_tex = (mode == ScreenMode::STREAMING || top_focus == 0) ? pill_red_tex : pill_idle_tex;
        SDL_Texture* ar_tex = (in_arcade || top_focus == 1) ? pill_blue_tex : pill_idle_tex;
        SDL_RenderCopy(ren, st_tex, nullptr, &r_stream);
        SDL_RenderCopy(ren, ar_tex, nullptr, &r_arcade);
        hit_zones.push_back({r_stream, HZ_TOP, 0});
        hit_zones.push_back({r_arcade, HZ_TOP, 1});
        aegis::blit_text(ren, f_small, "Streaming", st_tex == pill_red_tex ? aegis::text_on(pal.primary) : aegis::TEXT, 0, 0, true, r_stream);
        aegis::blit_text(ren, f_small, "Arcade", ar_tex == pill_blue_tex ? aegis::text_on(pal.arcade) : aegis::TEXT, 0, 0, true, r_arcade);

        // Right status pill + Apps (3x3 vector grid) + Settings (3-slider vector)
        const aegis::r3::TopBtns tb = aegis::r3::top_buttons(width, m.margin, m.top_y, m.pill_h, px(8));  // 0.9.0 R3: Energia at the right edge
        SDL_Rect r_power{tb.power.x, tb.power.y, tb.power.w, tb.power.h};
        SDL_Rect r_gear{tb.gear.x, tb.gear.y, tb.gear.w, tb.gear.h};
        SDL_Rect r_apps{tb.apps.x, tb.apps.y, tb.apps.w, tb.apps.h};
        hit_zones.push_back({r_apps, HZ_TOP, 2});
        hit_zones.push_back({r_gear, HZ_TOP, 3});
        hit_zones.push_back({r_power, HZ_TOP, 4});
        SDL_RenderCopy(ren, top_focus == 4 ? icon_btn_focus : icon_btn_tex, nullptr, &r_power);
        {  // power symbol: an open ring with a bar in the gap
            SDL_SetRenderDrawColor(ren, 241, 245, 249, 255);
            const int pcx = r_power.x + r_power.w / 2, pcy = r_power.y + r_power.h / 2 + px(1), pr = std::max(5, r_power.h / 4);
            for (int th = 0; th < 2; ++th) {
                SDL_Point pts[25];
                for (int i = 0; i <= 24; ++i) {
                    const double a = (-60.0 + 300.0 * i / 24.0 - 90.0) * 3.14159265358979 / 180.0;
                    pts[i] = SDL_Point{pcx + int(std::lround((pr - th) * std::cos(a))), pcy + int(std::lround((pr - th) * std::sin(a)))};
                }
                SDL_RenderDrawLines(ren, pts, 25);
            }
            SDL_Rect bar{pcx - std::max(1, px(1)), pcy - pr - px(3), std::max(2, px(2)), pr + px(2)};
            SDL_RenderFillRect(ren, &bar);
        }
        SDL_RenderCopy(ren, top_focus == 2 ? icon_btn_focus : icon_btn_tex, nullptr, &r_apps);
        SDL_RenderCopy(ren, top_focus == 3 ? icon_btn_focus : icon_btn_tex, nullptr, &r_gear);
        SDL_SetRenderDrawColor(ren, 241, 245, 249, 255);
        int dot = std::max(3, px(4));
        int dstep = dot + std::max(2, px(2));
        int gx = r_apps.x + (r_apps.w - (dot + dstep * 2)) / 2;
        int gy = r_apps.y + (r_apps.h - (dot + dstep * 2)) / 2;
        for (int rr = 0; rr < 3; ++rr) {
            for (int cc = 0; cc < 3; ++cc) {
                SDL_Rect cell{gx + cc * dstep, gy + rr * dstep, dot, dot};
                SDL_RenderFillRect(ren, &cell);
            }
        }
        int sw = px(16), sh = std::max(2, px(2));
        int sx0 = r_gear.x + (r_gear.w - sw) / 2;
        int sy0 = r_gear.y + px(11);
        int ksz = std::max(4, px(5));
        int knobs[] = {sx0 + px(3), sx0 + px(10), sx0 + px(5)};
        for (int i = 0; i < 3; ++i) {
            SDL_Rect bar{sx0, sy0 + i * px(7), sw, sh};
            SDL_RenderFillRect(ren, &bar);
            SDL_Rect knob{knobs[i], bar.y - (ksz - sh) / 2, ksz, ksz};
            SDL_RenderFillRect(ren, &knob);
        }

        if (st.show_top_clock) {
            char clk[64];
            std::snprintf(clk, sizeof(clk), "%s  |  %s", st.ip.c_str(), aegis::advui::format_clock(tm_now.tm_hour, tm_now.tm_min, time_ctl.h12()).c_str());
            int cw = 0, ch = 0;
            if (SDL_Texture* ctex = aegis::cache_inst::texts().get(ren, f_small, clk, aegis::MUTED, &cw, &ch)) {
                SDL_Rect cdst{r_apps.x - px(16) - cw, m.top_y + (m.pill_h - ch) / 2, cw, ch};
                SDL_RenderCopy(ren, ctex, nullptr, &cdst);
            }
        }

        // LAYER 2: Active Mode Content
        if (mode == ScreenMode::STREAMING) {
            auto vis_apps = visible_dock_apps();
            if (dock_idx >= int(vis_apps.size())) dock_idx = std::max(0, int(vis_apps.size()) - 1);
            int hero_x = m.margin;
            int hero_y = m.content_y + px(18);
            const bool show_apk_qr = aegis::hub::show_apk_qr_home(st.show_qr_home, st.paired_phones);  // 0.9.0 (E6): only while no phone is paired
            int hero_max_w = show_apk_qr ? (width - m.margin * 2 - m.qr_card_w - px(28)) : (width - m.margin * 2);

            // Badge
            SDL_Rect bpill{hero_x, hero_y, px(120), px(26)};
            aegis::blit_rounded_box(ren, bpill, bpill.h / 2, Color{pal.primary.r, pal.primary.g, pal.primary.b, 60}, pal.primary, 1, false);
            aegis::blit_text(ren, f_tiny, "DESTACADO", aegis::TEXT, 0, 0, true, bpill);

            const std::string hero_name = !vis_apps.empty() ? st.apps[vis_apps[0]].name : std::string("Aegis OS");
            aegis::blit_text(ren, f_hero, hero_name, aegis::TEXT, hero_x, hero_y + px(38), false, {}, hero_max_w);
            aegis::blit_text(ren, f_small, "TV en vivo, peliculas y series", aegis::MUTED, hero_x, hero_y + px(94), false, {}, hero_max_w);

            SDL_Rect r_cta1{hero_x, hero_y + px(136), cta_w, cta_h};
            SDL_Rect r_cta2{hero_x + cta_w + px(12), hero_y + px(136), cta_w, cta_h};
            SDL_RenderCopy(ren, (top_focus < 0 && stream_focus == 0) ? cta_red_on : cta_red_off, nullptr, &r_cta1);
            SDL_RenderCopy(ren, (top_focus < 0 && stream_focus == 1) ? cta_sec_on : cta_sec_off, nullptr, &r_cta2);
            hit_zones.push_back({r_cta1, HZ_STREAM_CTA, 0});
            hit_zones.push_back({r_cta2, HZ_STREAM_CTA, 1});
            aegis::blit_text(ren, f_small, "Abrir " + hero_name,
                             aegis::text_on((top_focus < 0 && stream_focus == 0) ? pal.primary : aegis::dim3_4(pal.primary)), 0, 0, true, r_cta1);
            aegis::blit_text(ren, f_small, "Todas las Apps", aegis::TEXT, 0, 0, true, r_cta2);

            // Companion QR Card (Right)
            if (show_apk_qr) {
                SDL_Rect qr_card{width - m.margin - m.qr_card_w, m.content_y + px(6), m.qr_card_w, m.qr_card_h};
                SDL_RenderCopy(ren, qr_card_tex, nullptr, &qr_card);
                // 0.8.7: the card says "Control Remoto APK": its QR opens the APK file itself when the TV has it
                // (before it opened the home page, which had no APK link). Without an APK, the home page as before.
                const bool home_apk = st.apk_qr_size >= 21 && !st.apk_qr_bits.empty();
                SDL_Texture* qr_tex = home_apk ? cache.get_qr(st.apk_qr_size, st.apk_qr_bits, m.qr_box) : cache.get_qr(st.qr_size, st.qr_bits, m.qr_box);
                if (qr_tex) {
                    SDL_Rect qdst{qr_card.x + (qr_card.w - m.qr_box) / 2, qr_card.y + px(14), m.qr_box, m.qr_box};
                    SDL_RenderCopy(ren, qr_tex, nullptr, &qdst);
                }
                aegis::blit_text(ren, f_tiny, "Control Remoto APK", aegis::TEXT, qr_card.x + px(14), qr_card.y + px(16) + m.qr_box + px(8), true, SDL_Rect{qr_card.x, qr_card.y + px(16) + m.qr_box + px(8), qr_card.w, px(20)});
                char pin_line[64];
                std::snprintf(pin_line, sizeof(pin_line), "http://%s:8765  |  PIN %s", st.ip.c_str(), st.pin.c_str());
                aegis::blit_text(ren, f_tiny, pin_line, pal.arcade, 0, 0, true, SDL_Rect{qr_card.x, qr_card.y + m.qr_card_h - px(32), qr_card.w, px(22)});
            }

            // 0.9.0 R3 row 2 of 3: Continuar jugando = the recent games, between the hero buttons and the dock. No room (small screens) = no row.
            home_strip_n = 0;
            home_strip_games.clear();
            if (st.recents.size() > 0 && !st.arcade_active) {
                const int strip_y0 = hero_y + px(136) + cta_h;
                const aegis::r3::Strip strp = aegis::r3::continue_strip(m.margin, strip_y0, m.dock_y, hero_max_w, px(12), px(22), px(210), px(52), px(78), 5);
                const auto sgames = aegis::r3::strip_games(st.recents, st.games, strp.tiles.size());
                const size_t shown = std::min(sgames.size(), strp.tiles.size());
                if (shown > 0) {
                    home_strip_n = int(shown);
                    home_strip_games.assign(sgames.begin(), sgames.begin() + std::ptrdiff_t(shown));
                    strip_idx = std::clamp(strip_idx, 0, home_strip_n - 1);
                    aegis::blit_text(ren, f_tiny, "Continuar jugando", aegis::MUTED, strp.area.x, strp.area.y);
                    for (size_t si = 0; si < shown; ++si) {
                        const aegis::r3::Box& tb2 = strp.tiles[si];
                        SDL_Rect tr2{tb2.x, tb2.y, tb2.w, tb2.h};
                        const bool sel2 = (top_focus < 0 && stream_focus == 3 && strip_idx == int(si));
                        aegis::blit_rounded_box(ren, tr2, px(10), sel2 ? Color{42, 48, 59, 240} : pal.pill_bg, sel2 ? pal.arcade : pal.border, sel2 ? 2 : 1, false);
                        hit_zones.push_back({tr2, HZ_HOME_TILE, int(si)});
                        aegis::blit_text(ren, f_small, home_strip_games[si].title, aegis::TEXT, tr2.x + px(12), tr2.y + px(8), false, {}, tr2.w - px(24));
                        aegis::blit_text(ren, f_tiny, home_strip_games[si].system_label, aegis::MUTED, tr2.x + px(12), tr2.y + px(32), false, {}, tr2.w - px(24));
                    }
                }
            }

            // Bottom Glass App Dock (Unclipped)
            SDL_Rect r_dock{m.margin, m.dock_y, dock_w, m.dock_h};
            SDL_RenderCopy(ren, dock_panel_tex, nullptr, &r_dock);
            aegis::blit_text(ren, f_tiny, "APLICACIONES", aegis::MUTED, r_dock.x + px(18), r_dock.y + px(10));

            int max_scroll = std::max(0, int(vis_apps.size()) - m.dock_visible);
            int start_i = std::max(0, std::min(dock_scroll, max_scroll));
            int count_vis = std::min(m.dock_visible, int(vis_apps.size()) - start_i);
            float scroll_frac = anim_dock_scroll - float(start_i);
            int tx = r_dock.x + px(16) - int(scroll_frac * (m.dock_tile_w + m.dock_gap) * 0.25f);
            int ty = r_dock.y + px(36);
            for (int i = 0; i < count_vis; ++i) {
                int v_idx = start_i + i;
                const auto& app = st.apps[vis_apps[v_idx]];
                bool is_sel = (top_focus < 0 && stream_focus == 2 && dock_idx == v_idx);
                SDL_Rect tr{tx, ty - (is_sel ? px(4) : 0), m.dock_tile_w, m.dock_tile_h};
                SDL_RenderCopy(ren, is_sel ? tile_red_focus : tile_idle_tex, nullptr, &tr);
                hit_zones.push_back({tr, HZ_DOCK, v_idx});

                aegis::Color badge_c = aegis::parse_hex_color(app.color_hex, pal.primary);
                SDL_Rect bdg{tr.x + px(12), tr.y + px(12), px(38), px(28)};
                if (SDL_Texture* ftex = !app.icon_path.empty() ? cache.get_image(app.icon_path) : nullptr) {
                    SDL_Rect idst{tr.x + px(12), tr.y + px(8), px(36), px(36)};
                    SDL_RenderCopy(ren, ftex, nullptr, &idst);
                } else {
                    aegis::blit_rounded_box(ren, bdg, px(8), badge_c, badge_c, 0, false);
                    aegis::blit_text(ren, f_tiny, app.short_label, aegis::TEXT, 0, 0, true, bdg);
                }
                aegis::blit_text(ren, f_small, app.name, aegis::TEXT, tr.x + px(12), tr.y + px(st.show_app_tags ? 48 : 54), false, {}, tr.w - px(20));
                if (st.show_app_tags) {
                    aegis::blit_text(ren, f_tiny, app.tag, aegis::MUTED, tr.x + px(12), tr.y + px(70), false, {}, tr.w - px(20));
                }
                tx += m.dock_tile_w + m.dock_gap;
            }
        } else if (mode == ScreenMode::ARCADE_WHEEL) {
            const auto& cur = systems[wheel_idx];
            int sx = m.margin;
            int sy = m.content_y + px(28);
            int max_left_w = m.wheel_x - m.margin - px(24);

            SDL_Texture* s_ico = cache.get_image(find_asset("systems/" + cur.key + ".png"));
            if (s_ico) {
                SDL_Rect idst{sx, sy, px(44), px(44)};
                SDL_RenderCopy(ren, s_ico, nullptr, &idst);
                aegis::blit_text(ren, f_tiny, "ARCADE", aegis::ARCADE_BLUE, sx + px(56), sy + px(4));
                aegis::blit_text(ren, f_tiny, cur.short_core, aegis::MUTED, sx + px(56), sy + px(22));
            }
            aegis::blit_text(ren, f_hero, upper_ascii(cur.label), aegis::TEXT, sx, sy + px(60), false, {}, max_left_w);
            char cnt_line[64];
            std::snprintf(cnt_line, sizeof(cnt_line), "%d %s", cur.count, cur.count == 1 ? "juego" : "juegos");
            aegis::blit_text(ren, f_small, cnt_line, aegis::MUTED, sx, sy + px(116));
            if (aegis::r3::bios_missing(st, cur.key)) aegis::blit_text(ren, f_small, "Falta BIOS", aegis::WARN_AMBER, sx + px(170), sy + px(116), false, {}, std::max(px(80), max_left_w - px(170)));  // 0.9.0 R3

            SDL_Rect r_b1{sx, sy + px(158), cta_w, cta_h};
            SDL_Rect r_b2{sx + cta_w + px(12), sy + px(158), cta_w, cta_h};
            SDL_RenderCopy(ren, (top_focus < 0 && wheel_btn == 1) ? cta_blue_on : cta_blue_off, nullptr, &r_b1);
            SDL_RenderCopy(ren, (top_focus < 0 && wheel_btn == 2) ? cta_sec_on : cta_sec_off, nullptr, &r_b2);
            hit_zones.push_back({r_b1, HZ_WHEEL_BTN, 1});
            hit_zones.push_back({r_b2, HZ_WHEEL_BTN, 2});
            aegis::blit_text(ren, f_small, "Ver Juegos",
                             aegis::text_on((top_focus < 0 && wheel_btn == 1) ? pal.arcade : aegis::dim3_4(pal.arcade)), 0, 0, true, r_b1);
            aegis::blit_text(ren, f_small, "Gestor ROMs", aegis::TEXT, 0, 0, true, r_b2);

            if (!st.recents.empty()) {
                int ry = m.hint_y - px(82);
                aegis::blit_text(ren, f_tiny, "REANUDAR", aegis::ARCADE_BLUE, sx, ry);
                aegis::blit_text(ren, f_small, st.recents[0].title, aegis::TEXT, sx, ry + px(22), false, {}, max_left_w);
            }

            // Right Curved Console Wheel (ZERO background rectangle!)
            int center_y = m.content_y + (m.content_h - m.wheel_row_h) / 2;
            int n = int(systems.size());
            int wheel_shift_px = int(anim_wheel_slide * px(26));
            for (int off = -3; off <= 3; ++off) {
                int idx = (wheel_idx + off + n) % n;
                const auto& sys = systems[idx];
                int row_y = center_y + off * (m.wheel_row_h + px(6)) + wheel_shift_px;
                if (row_y < m.content_y || row_y + m.wheel_row_h > m.hint_y - px(6)) continue;
                int curve = int(std::pow(std::abs(off), 1.45) * px(14));
                int row_x = m.wheel_x + curve;
                bool active = (off == 0);
                SDL_Rect wr{row_x, row_y, m.wheel_w - px(16), m.wheel_row_h};
                if (active) {
                    SDL_RenderCopy(ren, wheel_active_tex, nullptr, &wr);
                }
                hit_zones.push_back({wr, HZ_WHEEL_ROW, idx});
                SDL_Texture* ico = cache.get_image(find_asset("systems/" + sys.key + ".png"));
                if (ico) {
                    int isz = active ? px(34) : px(26);
                    SDL_Rect idst{row_x + px(16), row_y + (m.wheel_row_h - isz) / 2, isz, isz};
                    SDL_SetTextureAlphaMod(ico, active ? 255 : 155);
                    SDL_RenderCopy(ren, ico, nullptr, &idst);
                    SDL_SetTextureAlphaMod(ico, 255);
                }
                aegis::Color col = active ? aegis::TEXT : aegis::MUTED;
                aegis::blit_text(ren, active ? f_mid : f_small, upper_ascii(sys.label), col, row_x + px(62), row_y + px(active ? 16 : 20), false, {}, m.wheel_w - px(120));
                const bool row_bios = aegis::r3::bios_missing(st, sys.key);  // 0.9.0 R3: "Falta BIOS" badge
                if (row_bios) aegis::blit_text(ren, f_tiny, "Falta BIOS", aegis::WARN_AMBER, row_x + px(62), row_y + px(2), false, {}, px(100));
                if (st.needs_gpu_systems.count(sys.key) && aegis::no_real_gpu(st)) {
                    aegis::blit_text(ren, f_tiny, "puede no funcionar", aegis::STREAM_RED, row_x + px(row_bios ? 130 : 62), row_y + px(2), false, {}, m.wheel_w - px(row_bios ? 190 : 120));
                }
                if (sys.count > 0) {
                    char nb[16];
                    std::snprintf(nb, sizeof(nb), "%d", sys.count);
                    aegis::blit_text(ren, f_tiny, nb, active ? aegis::ARCADE_BLUE : aegis::MUTED, row_x + m.wheel_w - px(52), row_y + px(22));
                }
            }
        } else if (mode == ScreenMode::ARCADE_GAMES) {
            const auto& cur_sys = systems[wheel_idx];
            auto g_list = games_for_system(st.games, cur_sys.key, rom_search);
            int sx = m.margin;
            int sy = m.content_y + px(4);

            SDL_Rect r_back{sx, sy, px(136), px(30)};
            SDL_RenderCopy(ren, game_focus == 4 ? cta_sec_on : cta_sec_off, nullptr, &r_back);
            hit_zones.push_back({r_back, HZ_GAME_BTN, 4});
            aegis::blit_text(ren, f_tiny, "<  CONSOLAS", aegis::ARCADE_BLUE, 0, 0, true, r_back);

            SDL_Rect r_search{sx + px(148), sy, px(280), px(30)};
            aegis::blit_rounded_box(ren, r_search, px(8), rom_search_active ? Color{42, 48, 59, 244} : aegis::PILL_BG, (game_focus == 5 || rom_search_active) ? aegis::ARCADE_BLUE : aegis::CARD_BORDER, (game_focus == 5 || rom_search_active) ? 2 : 1, false);
            hit_zones.push_back({r_search, HZ_GAME_BTN, 5});
            std::string slbl = rom_search.empty() ? (rom_search_active ? "Escribe para buscar..." : "Buscar ROM...") : ("Buscar: " + rom_search);
            aegis::blit_text(ren, f_tiny, slbl, rom_search_active ? aegis::TEXT : aegis::ARCADE_BLUE, r_search.x + px(10), r_search.y + px(6), false, {}, r_search.w - px(20));

            // 0.9.0 (A#12): order and filter chips, and where we are in the list.
            SDL_Rect r_ord{r_search.x + r_search.w + px(12), sy, px(150), px(30)};
            SDL_Rect r_flt{r_ord.x + r_ord.w + px(10), sy, px(190), px(30)};
            for (int ci = 0; ci < 2; ++ci) {
                const SDL_Rect& cr = ci == 0 ? r_ord : r_flt;
                const bool csel = game_focus == 6 + ci;
                aegis::blit_rounded_box(ren, cr, px(8), aegis::PILL_BG, csel ? aegis::ARCADE_BLUE : aegis::CARD_BORDER, csel ? 2 : 1, false);
                hit_zones.push_back({cr, HZ_GAME_BTN, 6 + ci});
                const std::string ctxt = ci == 0 ? std::string("Orden: ") + aegis::glist::order_label(g_order) : std::string("Filtro: ") + aegis::glist::filter_label(g_filter);
                aegis::blit_text(ren, f_tiny, ctxt, csel ? aegis::TEXT : aegis::ARCADE_BLUE, 0, 0, true, cr);
            }
            if (!g_list.empty()) {
                const std::string pos = std::to_string(std::min(game_idx, int(g_list.size()) - 1) + 1) + " / " + std::to_string(g_list.size());
                aegis::blit_text(ren, f_tiny, pos, aegis::MUTED, r_flt.x + r_flt.w + px(14), sy + px(7), false, {}, std::max(px(60), width - m.margin - (r_flt.x + r_flt.w + px(14))));
            }

            if (g_list.empty() && cur_sys.key == kSearchKey) {
                // 0.9.0 (A#14): the search in all consoles: what to do, and the last 5 searches (up / down, Enter loads one).
                SDL_Rect empty_card{m.margin, sy + px(54), width - m.margin * 2, px(190)};
                aegis::blit_rounded_box(ren, empty_card, m.radius, aegis::PANEL_BG, aegis::CARD_BORDER, 1, true);
                aegis::blit_text(ren, f_mid, rom_search.empty() ? "Buscar en todas las consolas" : "Sin resultados para: " + rom_search, aegis::TEXT, empty_card.x + px(24), empty_card.y + px(16), false, {}, empty_card.w - px(48));
                if (rom_search.empty() && !g_search_hist.empty()) {
                    aegis::blit_text(ren, f_tiny, "Ultimas busquedas (arriba / abajo y Aceptar):", aegis::MUTED, empty_card.x + px(24), empty_card.y + px(52), false, {}, empty_card.w - px(48));
                    for (size_t hi = 0; hi < g_search_hist.size(); ++hi) {
                        SDL_Rect hr{empty_card.x + px(24), empty_card.y + px(76) + int(hi) * px(22), px(360), px(20)};
                        hit_zones.push_back({hr, HZ_GAME_BTN, 100 + int(hi)});
                        const bool hsel = int(hi) == hist_pick;
                        aegis::blit_text(ren, f_tiny, (hsel ? "> " : "  ") + g_search_hist[hi], hsel ? pal.arcade : aegis::TEXT, hr.x, hr.y, false, {}, hr.w);
                    }
                } else if (rom_search.empty()) {
                    aegis::blit_text(ren, f_tiny, "Escribe el nombre de un juego. Busca en todas las consolas a la vez.", aegis::MUTED, empty_card.x + px(24), empty_card.y + px(52), false, {}, empty_card.w - px(48));
                }
            } else if (g_list.empty()) {
                SDL_Rect empty_card{m.margin, sy + px(54), width - m.margin * 2, px(190)};
                aegis::blit_rounded_box(ren, empty_card, m.radius, aegis::PANEL_BG, aegis::CARD_BORDER, 1, true);
                aegis::blit_text(ren, f_big, "Sin juegos en " + cur_sys.label, aegis::TEXT, 0, 0, true, SDL_Rect{empty_card.x, empty_card.y + px(34), empty_card.w, px(44)});
                char msg[96];
                std::snprintf(msg, sizeof(msg), "Sube ROMs por Wi-Fi en http://%s:8765/arcade", st.ip.c_str());
                aegis::blit_text(ren, f_small, msg, aegis::ARCADE_BLUE, 0, 0, true, SDL_Rect{empty_card.x, empty_card.y + px(96), empty_card.w, px(30)});
            } else {
                if (game_idx >= int(g_list.size())) game_idx = int(g_list.size()) - 1;
                const auto& g = g_list[game_idx];

                aegis::blit_text(ren, f_big, g.title, aegis::TEXT, sx, sy + px(42), false, {}, width - m.margin * 2);
                aegis::blit_text(ren, f_small, g.system_label + "  |  " + friendly_core(g.core_name), aegis::MUTED, sx, sy + px(82));
                {  // 0.9.1: "Jugadores: 2" / "sin datos" right after the console and core (same line, measured width)
                    int sw = 0, sh = 0;
                    const std::string sub = g.system_label + "  |  " + friendly_core(g.core_name);
                    if (f_small && TTF_SizeUTF8(f_small, sub.c_str(), &sw, &sh) != 0) sw = 0;
                    const int px0 = sx + sw + px(28);
                    if (px0 < width - m.margin - px(120))
                        aegis::blit_text(ren, f_small, aegis::glist::players_line(g), g.players_known ? aegis::ARCADE_BLUE : aegis::MUTED, px0, sy + px(82), false, {}, width - m.margin - px0);
                }

                SDL_Rect cov_dst{sx, sy + px(114), m.cover_w, m.cover_h};
                SDL_RenderCopy(ren, car_idle_tex, nullptr, &cov_dst);
                if (SDL_Texture* ct = cache.get_image(g.cover_path)) {
                    SDL_Rect in{cov_dst.x + 4, cov_dst.y + 4, cov_dst.w - 8, cov_dst.h - 8};
                    SDL_RenderCopy(ren, ct, nullptr, &in);
                } else {
                    aegis::blit_text(ren, f_big, upper_ascii(g.system_key), aegis::ARCADE_BLUE, 0, 0, true, cov_dst);
                }

                int bx1 = sx + m.cover_w + px(22);
                int by1 = sy + px(118);
                SDL_Rect b_play{bx1, by1, cta_w, cta_h};
                SDL_Rect b_fav{bx1, by1 + cta_h + px(10), cta_w, cta_h};
                SDL_Rect b_mgr{bx1, by1 + (cta_h + px(10)) * 2, cta_w, cta_h};
                SDL_RenderCopy(ren, game_focus == 0 ? cta_blue_on : cta_blue_off, nullptr, &b_play);
                SDL_RenderCopy(ren, game_focus == 1 ? cta_sec_on : cta_sec_off, nullptr, &b_fav);
                SDL_RenderCopy(ren, game_focus == 2 ? cta_sec_on : cta_sec_off, nullptr, &b_mgr);
                hit_zones.push_back({b_play, HZ_GAME_BTN, 0});
                hit_zones.push_back({b_fav, HZ_GAME_BTN, 1});
                hit_zones.push_back({b_mgr, HZ_GAME_BTN, 2});
                aegis::blit_text(ren, f_small, "Jugar Ahora",
                                 aegis::text_on(game_focus == 0 ? pal.arcade : aegis::dim3_4(pal.arcade)), 0, 0, true, b_play);
                aegis::blit_text(ren, f_small, g.favorite ? "Quitar Favorito" : "Favorito", g.favorite ? aegis::GOLD_FAV : aegis::TEXT, 0, 0, true, b_fav);
                aegis::blit_text(ren, f_small, "Gestor Web", aegis::TEXT, 0, 0, true, b_mgr);

                // Bottom single-row cover carousel
                int cy = m.hint_y - car_tile_h - px(36);
                aegis::blit_text(ren, f_tiny, "COLECCION", aegis::MUTED, sx, cy - px(22));
                int max_vis = std::max(4, (width - m.margin * 2) / (car_tile_w + px(12)));
                int s_i = std::max(0, std::min(game_scroll, std::max(0, int(g_list.size()) - max_vis)));
                int vis_n = std::min(max_vis, int(g_list.size()) - s_i);
                int cx = sx;
                for (int i = 0; i < vis_n; ++i) {
                    int idx = s_i + i;
                    const auto& item = g_list[idx];
                    bool sel = (idx == game_idx);
                    SDL_Rect tile{cx, cy - (sel ? px(6) : 0), car_tile_w, car_tile_h};
                    SDL_RenderCopy(ren, sel ? car_focus_tex : car_idle_tex, nullptr, &tile);
                    hit_zones.push_back({tile, HZ_GAME_CARD, idx});
                    if (SDL_Texture* ct = cache.get_image(item.cover_path)) {
                        SDL_Rect pic{tile.x + 6, tile.y + 6, tile.w - 12, tile.h - 32};
                        SDL_RenderCopy(ren, ct, nullptr, &pic);
                    } else {
                        SDL_Rect pic{tile.x + 6, tile.y + 6, tile.w - 12, tile.h - 32};
                        aegis::blit_text(ren, f_tiny, upper_ascii(item.system_key), pal.arcade, 0, 0, true, pic);
                    }
                    {  // 0.9.1: short "2 J" badge, reserved first so the title is cut before it, never under it
                        const std::string pb = aegis::glist::players_badge(item);
                        int bw = 0, bh = 0;
                        std::string tbuf;
                        if (!pb.empty()) {
                            const std::string& pbt = aegis::i18n::tr(pb, tbuf);
                            if (f_tiny && TTF_SizeUTF8(f_tiny, pbt.c_str(), &bw, &bh) != 0) bw = 0;
                            aegis::blit_text(ren, f_tiny, pb, aegis::ARCADE_BLUE, tile.x + tile.w - 6 - bw, tile.y + tile.h - px(22));
                        }
                        aegis::blit_text(ren, f_tiny, item.title, aegis::TEXT, tile.x + 6, tile.y + tile.h - px(22), false, {}, std::max(px(20), tile.w - 12 - (bw ? bw + px(6) : 0)));
                    }
                    cx += car_tile_w + px(12);
                }
                // Decode the two covers on each side in the background so scrolling does not stutter (B1).
                for (int k = 1; k <= 2; ++k) {
                    if (s_i - k >= 0) cache.preload(g_list[s_i - k].cover_path);
                    if (s_i + vis_n - 1 + k < int(g_list.size())) cache.preload(g_list[s_i + vis_n - 1 + k].cover_path);
                }
            }
        } else if (mode == ScreenMode::ALL_APPS) {
            aegis::blit_text(ren, f_tiny, "TODAS LAS APLICACIONES", aegis::STREAM_RED, m.margin, m.content_y + px(4));
            int cols = (width >= 1200) ? 5 : 4;
            int gx0 = m.margin;
            int gy0 = m.content_y + px(32);
            int gap = px(14);
            int tw = (width - m.margin * 2 - gap * (cols - 1)) / cols;
            int th = px(110);
            int scroll_row = std::max(0, (all_apps_idx / cols) - 1);
            int start_idx = scroll_row * cols;
            for (int k = 0; (start_idx + k) < int(st.apps.size()) + 1; ++k) {
                int i = start_idx + k;
                int r = k / cols, c = k % cols;
                int x = gx0 + c * (tw + gap), y = gy0 + r * (th + gap);
                if (y + th > m.hint_y - px(8)) break;
                if (i == int(st.apps.size())) {
                    // Last tile: not an app, a button.
                    bool bsel = (top_focus < 0 && all_apps_idx == i);
                    SDL_Rect bcard{x, y, tw, th};
                    aegis::blit_rounded_box(ren, bcard, px(14), bsel ? Color{36, 24, 34, 242} : aegis::CARD_BG, bsel ? aegis::STREAM_RED : aegis::CARD_BORDER, bsel ? 2 : 1, true);
                    hit_zones.push_back({bcard, HZ_ALL_APP, i});
                    aegis::blit_text(ren, f_mid, "+", aegis::STREAM_RED, x + px(14), y + px(8));
                    aegis::blit_text(ren, f_small, "Agregar apps de streaming", aegis::TEXT, x + px(14), y + px(54), false, {}, tw - px(24));
                    aegis::blit_text(ren, f_tiny, "YouTube, Netflix, Disney+, Max...", aegis::MUTED, x + px(14), y + px(78), false, {}, tw - px(24));
                    break;
                }
                const auto& app = st.apps[i];
                bool sel = (top_focus < 0 && all_apps_idx == i);
                SDL_Rect card{x, y, tw, th};
                aegis::blit_rounded_box(ren, card, px(14), sel ? Color{36, 24, 34, 242} : aegis::CARD_BG, sel ? aegis::STREAM_RED : aegis::CARD_BORDER, sel ? 2 : 1, true);
                hit_zones.push_back({card, HZ_ALL_APP, i});
                aegis::Color bc = aegis::parse_hex_color(app.color_hex, aegis::STREAM_RED);
                SDL_Rect bdg{x + px(14), y + px(14), px(42), px(30)};
                if (SDL_Texture* ftex = !app.icon_path.empty() ? cache.get_image(app.icon_path) : nullptr) {
                    SDL_Rect idst{x + px(14), y + px(10), px(40), px(40)};
                    SDL_RenderCopy(ren, ftex, nullptr, &idst);
                } else {
                    aegis::blit_rounded_box(ren, bdg, px(8), bc, bc, 0, false);
                    aegis::blit_text(ren, f_tiny, app.short_label, aegis::TEXT, 0, 0, true, bdg);
                }
                aegis::blit_text(ren, f_small, app.name, aegis::TEXT, x + px(14), y + px(st.show_app_tags ? 54 : 60), false, {}, tw - px(24));
                if (st.show_app_tags) {
                    aegis::blit_text(ren, f_tiny, app.hidden ? "Oculta en Inicio" : app.tag, app.hidden ? pal.primary : aegis::MUTED, x + px(14), y + px(78), false, {}, tw - px(24));
                }
            }
        }

        // MODALS (Settings 2-Panel Hub / Quick Dock / Web Hint / Wizard / Context Menu)
        if (modal != ModalKind::NONE) {
            SDL_SetRenderDrawColor(ren, 4, 7, 14, 224);
            SDL_Rect full_scrim{0, 0, width, height};
            SDL_RenderFillRect(ren, &full_scrim);
            int slide_y = int((1.0f - anim_modal_t) * px(18));
            // 0.8.7: the last step of the wizard (two QR codes) gets a box as tall as the screen allows (qrlayout.hpp).
            const bool qr_step = (modal == ModalKind::SETUP_WIZARD && wiz_step == 4);
            const int mh = qr_step ? aegis::wizard_qr_box_h(height, modal_h, m.scale) : modal_h;
            SDL_Rect mr{(width - modal_w) / 2, (height - mh) / 2 + (qr_step ? 0 : slide_y), modal_w, mh};
            if (qr_step) aegis::blit_rounded_box(ren, mr, px(20), Color{pal.bg_top.r, pal.bg_top.g, pal.bg_top.b, 253}, pal.border, 2, true);
            else SDL_RenderCopy(ren, modal_bg_tex, nullptr, &mr);
            int mx = mr.x + px(28), my = mr.y + px(24);
            if (modal == ModalKind::SETTINGS) {
                aegis::blit_text(ren, f_big, "Ajustes del Sistema", aegis::TEXT, mx, my);
                // 0.9.0 A#18: widths are measured (TTF_SizeUTF8 on the text as it is drawn, translated), not fixed pixels.
                auto text_w = [&](TTF_Font* f, const std::string& s) {
                    std::string tbuf;
                    const std::string& t = aegis::i18n::tr(s, tbuf);
                    int w = 0, h = 0;
                    if (f && !t.empty() && TTF_SizeUTF8(f, t.c_str(), &w, &h) != 0) w = 0;
                    return w;
                };
                {
                    const std::string keys_hint = "B/Esc Cerrar  |  Izq/Der ajustar  |  Enter seleccionar";
                    const int kw = text_w(f_tiny, keys_hint);
                    const int kx = mr.x + mr.w - px(28) - kw;
                    if (kx > mx + text_w(f_big, "Ajustes del Sistema") + px(24)) aegis::blit_text(ren, f_tiny, keys_hint, aegis::MUTED, kx, my + px(8));
                }
                my += px(46);

                int side_w = std::max(px(222), std::min(text_w(f_small, "Hora, idioma y acceso facil") + px(34), modal_w / 3));
                int gap_x = px(22);
                int right_x = mx + side_w + gap_x;
                int right_w = mr.x + mr.w - px(28) - right_x;

                // Panel izquierdo: 5 categorias
                for (int ci = 0; ci < kSettingsCatCount; ++ci) {
                    SDL_Rect cr{mx, my + ci * px(50), side_w, px(42)};
                    bool active = (ci == set_cat);
                    bool foc = (active && set_focus == 0);
                    Color cbg = active ? Color{Uint8(pal.arcade.r / 6 + 16), Uint8(pal.arcade.g / 6 + 22), Uint8(pal.arcade.b / 6 + 34), 240} : pal.pill_bg;
                    Color cbd = foc ? aegis::TEXT : (active ? pal.arcade : pal.border);
                    aegis::blit_rounded_box(ren, cr, px(10), cbg, cbd, foc ? 2 : 1, active);
                    hit_zones.push_back({cr, HZ_SET_CAT, ci});
                    aegis::blit_text(ren, f_small, aegis::smenu::cat_name(ci).es, active ? aegis::TEXT : aegis::MUTED, cr.x + px(14), cr.y + px(10), false, {}, cr.w - px(24));
                }

                // Panel derecho: opciones dinamicas por categoria
                struct Opt { std::string label; std::string val; };
                // 0.9.0: every old category is built (the menu of settingsmenu.hpp picks rows from them by coordinates).
                std::vector<Opt> opts_legacy[7];
                auto bg_name = [](const std::string& v) -> std::string {
                    if (v == "solid:black") return "OLED Negro";
                    if (v == "solid:gradient") return "Degradado Tema";
                    return "Default";
                };
                for (int lc = 0; lc < 7; ++lc) {
                std::vector<Opt>& opts = opts_legacy[lc];
                if (lc == 0) {
                    std::string tname = "Aegis Classic";
                    if (st.ui_theme == "custom") tname = st.custom_theme_name.empty() ? std::string("Personalizado") : st.custom_theme_name;
                    else if (st.ui_theme == "emerald") tname = "Esmeralda";
                    else if (st.ui_theme == "amber") tname = "Ambar Pro";
                    else if (st.ui_theme == "mono") tname = "Mono Grafito";
                    opts = {
                        {"Tema de Color", tname},
                        {"Fondo de Streaming", bg_name(st.bg_streaming)},
                        {"Fondo de Arcade", bg_name(st.bg_arcade)},
                        {"Mostrar QR en Inicio", st.show_qr_home ? "SI" : "NO"},
                        {"Mostrar Reloj e IP", st.show_top_clock ? "SI" : "NO"},
                        {"Mostrar Etiquetas Apps", st.show_app_tags ? "SI" : "NO"},
                        {"Escala de Interfaz", std::to_string(st.ui_scale_pct) + "%"},
                        {"Gestor de Apps (Ocultar / WebApp)", std::to_string(st.apps.size()) + " apps"},
                        {"Idioma / Language", st.lang == "en" ? "English" : "Espanol"},
                    };
                } else if (lc == 1) {
                    std::string osk_lbl = (st.osk_mode == "always") ? "Siempre" : ((st.osk_mode == "off") ? "Oculto" : "Auto");
                    opts = {
                        {"Modo Cursor Virtual", st.cursor_mode},
                        {"Velocidad del cursor", std::to_string(st.cursor_speed) + "x"},
                        {"Resolucion Pantalla", st.resolution.empty() ? "Auto" : st.resolution},
                        {"HDMI 720p DRM Streaming", st.switch_hdmi_720p ? "Activado" : "Desactivado"},
                        {"Teclado Virtual en Pantalla", osk_lbl},
                        {"Pantallas (Duplicar / Ampliar)", disp.available ? (display_layout_name(disp.layout) + " (" + std::to_string(display_connected_count()) + ")") : std::string("Sin datos")},
                        {"Resolucion de la Pantalla Principal", [&]() -> std::string {
                            // 0.8.6: the screen the list talks about (the lit one when the main one is off)
                            const aegis::ResPlan rp = aegis::plan_resolution(disp);
                            if (rp.kind == aegis::ResPlan::Kind::CHOOSE) return std::to_string(rp.outs.size()) + " pantallas";
                            int pi = rp.outs.empty() ? display_primary_index() : rp.outs[0];
                            return (pi >= 0 && !disp.outputs[pi].mode.empty()) ? disp.outputs[pi].mode : std::string("Auto");
                        }()},
                        {"Configurar Botones del Mando (< reinicia)", st.pad_custom ? "Personalizado" : "Predeterminado"},
                        {"Apagar Pantalla sin Actividad", st.screen_off_min == 0 ? std::string("Nunca") : std::to_string(st.screen_off_min) + " min"},
                        {"Ajustar a la pantalla", std::to_string(aegis::fit::shown_pct(st.access_safe_pct, st.ui_overscan)) + "%"},
                    };
                } else if (lc == 2) {
                    char hw_val[72], aud_val[64];
                    std::snprintf(hw_val, sizeof(hw_val), "%s | %s", st.hw_gpu.c_str(), st.eth_connected ? ("ETH " + st.eth_ip).c_str() : (st.wifi_connected ? st.wifi_ssid.c_str() : (st.bt_powered ? "BT ON" : "Red/BT")));
                    std::snprintf(aud_val, sizeof(aud_val), "%s", st.audio_active_label.empty() ? st.audio_backend.c_str() : st.audio_active_label.c_str());
                    opts = {
                        {"Red Wi-Fi y Bluetooth", hw_val},
                        {"Salida de Audio Activa", aud_val},
                        {"Volumen Maestro", std::to_string(st.audio_vol_pct) + "%"},
                        {"Auto-detectar Drivers y GPU", st.hw_has_drm ? "KMS activo" : "Escanear PCI/USB"},
                        {"Mandos y jugadores", "Orden, mapeo, A/B"},
                        {"Red avanzada", "Datos, prueba, guardadas"},
                        {"Sonido", st.audio_muted ? std::string("Silenciado") : std::string("Silenciar y probar")},
                        {"", ""}, {"", ""}, {"", ""}, {"", ""},  // rows 7..10 are the microphone ones, filled just below
                    };
                    // 0.9.1: sound input. Looking at this page only lists (refreshes at most every 5 s), it never records.
                    if (set_cat == 2 && modal == ModalKind::SETTINGS) mic_ctl.refresh_if_stale(backup_env);
                    opts[7] = {"Entrada de sonido", aegis::audioin::value_text(mic_ctl.info)};
                    opts[8] = {"Volumen de entrada", mic_ctl.info.available ? std::to_string(mic_ctl.info.volume_pct) + "%" : std::string("Sin microfono")};
                    opts[9] = {"Silenciar microfono", !mic_ctl.info.available ? std::string("Sin microfono") : (mic_ctl.info.muted ? "SI" : "NO")};
                    opts[10] = {"Probar microfono", mic_ctl.info.available ? std::string("3 s") : std::string("Sin microfono")};
                } else if (lc == 3) {
                    opts = {
                        {"Importar ROMs (Web / USB)", std::to_string(st.games.size()) + " juegos"},
                        {"Limitar FPS Nativo ROM", st.limit_retro_fps ? "Activado (60 Hz)" : "Sin limite"},
                        {"Descargar Caratulas (Scraper)", "Libretro DB"},
                        {"Reescanear ROMs y BIOS", std::to_string(systems.size()) + " consolas"},
                        {"Fondo por Consola", st.bg_per_system ? "SI" : "NO"},
                        {"Respaldar y restaurar (USB)", "Partidas y ajustes"},
                        {"Actualizar el sistema", "Version nueva o anterior"},
                        {"Ajustes avanzados de juegos", "Imagen, guardado, retardo"},
                        {"Controles de los juegos", "Botones de todos"},
                    };
                } else if (lc == 6) {
                    // Hora e idioma (wave 7C): the daemon keeps the zone and the format; the TV shows what it knows.
                    const auto& ti = time_ctl.info;
                    opts = {
                        {"Zona horaria", ti.present ? ti.tz_label : std::string("Mirando...")},
                        {"Formato de hora", time_ctl.h12() ? "12 horas" : "24 horas"},
                        {"Ajustar la hora por internet", ti.present ? aegis::advui::ntp_label(ti.ntp_state) : std::string("Mirando...")},
                        {"Idioma / Language", st.lang == "en" ? "English" : "Espanol"},
                    };
                } else if (lc == 5) {
                    opts = {
                        {"Margen seguro", std::to_string(st.access_safe_pct) + "%"},
                        {"Alto contraste", st.access_contrast ? "SI" : "NO"},
                        {"Foco con borde grueso", st.access_thick ? "SI" : "NO"},
                    };
                } else {
                    char rem_val[48], sys_val[64];
                    std::snprintf(rem_val, sizeof(rem_val), "PIN %s (%s:8765)", st.pin.c_str(), st.ip.c_str());
                    std::snprintf(sys_val, sizeof(sys_val), "Boot #%d | %d/%d MB libres", st.boots, st.mem_free_mb, st.mem_total_mb);
                    opts = {
                        {"Instalar en Disco Interno", "Ventoy / USB -> SSD"},
                        {"Olvidar celulares (PIN nuevo)", confirm_forget ? "CONFIRMAR" : rem_val},
                        {"Guardar Configuracion Persistente", std::string("Guardar ahora")},
                        {"Asistente de Configuracion Inicial", "Abrir guia"},
                        {"Reiniciar Interfaz Grafica", "aegis-ui"},
                        {"Reiniciar Equipo", confirm_reboot ? "CONFIRMAR REINICIO" : "Sistema"},
                        {"Apagar Equipo", confirm_poweroff ? "CONFIRMAR APAGADO" : "Sistema"},
                        {"Pedir PIN en Web y Control", st.require_pin ? "Activado" : "Desactivado"},
                        {"Guardar Diagnostico (USB)", "Para pedir ayuda"},
                        {"Apagar el equipo sin uso", aegis::advui::idle_label(st.power_idle_off_min)},
                        {"Informacion y mantenimiento", "Acerca de, USB, registros"},
                        {"Drivers", "Video, Wi-Fi, Bluetooth"},
                    };
                }
                }  // for lc

                // 0.9.0 A#19/A#16/A#15/A#18: rows come from the menu table (settingsmenu.hpp): 6 categories, 8 rows at
                // most, a plain label and a help line, drawn by kind (switch, slider, list, button), widths measured.
                const bool inst_hidden = install_row.hidden();
                std::vector<int> vis_rows;
                for (int k = 0; k < aegis::smenu::row_count(set_cat); ++k) {
                    if (!aegis::smenu::skipped(set_cat, k, inst_hidden)) vis_rows.push_back(k);
                }
                if (aegis::smenu::skipped(set_cat, settings_idx, inst_hidden)) settings_idx = aegis::smenu::step_row(set_cat, settings_idx, 1, inst_hidden);
                int sel_pos = 0;
                for (size_t k = 0; k < vis_rows.size(); ++k) {
                    if (vis_rows[k] == settings_idx) sel_pos = int(k);
                }
                const int help_h = px(30);
                const int n_vis = int(vis_rows.size());
                const int set_vis = std::max(3, (mr.y + mr.h - px(16) - help_h - my) / px(48));
                const bool need_bar = n_vis > set_vis;
                const int set_first = (set_focus == 1 && sel_pos >= set_vis) ? (sel_pos - set_vis + 1) : 0;
                const int rows_w = right_w - (need_bar ? px(14) : 0);
                const int row_pad = px(14), row_gap = px(12);
                int row_y = my;
                for (int pi = set_first; pi < n_vis && pi < set_first + set_vis; ++pi) {
                    const int i = vis_rows[size_t(pi)];
                    const aegis::smenu::Row& mrow = *aegis::smenu::row_at(set_cat, i);
                    const std::string rid = mrow.id;
                    SDL_Rect rr{right_x, row_y, rows_w, px(42)};
                    bool sel = (set_focus == 1 && i == settings_idx);
                    bool warn = (rid == "forget" && confirm_forget);
                    Color bdc = warn ? pal.primary : (sel ? pal.arcade : pal.border);
                    aegis::blit_rounded_box(ren, rr, px(9), sel ? Color{42, 48, 59, 242} : pal.pill_bg, bdc, sel ? 2 : 1, false);
                    hit_zones.push_back({rr, HZ_SETTINGS, i});
                    std::string val;
                    if (mrow.cat >= 0 && mrow.cat < 7 && mrow.row >= 0 && mrow.row < int(opts_legacy[mrow.cat].size())) val = opts_legacy[mrow.cat][size_t(mrow.row)].val;
                    if (rid == "power") val.clear();
                    const bool v_on = (val == "SI" || val.rfind("Activado", 0) == 0);
                    const bool v_off = (val == "NO" || val == "Desactivado" || val == "Sin limite");
                    const bool as_switch = mrow.kind == aegis::smenu::Kind::SWITCH && (v_on || v_off);
                    int bar_pct = -1;
                    if (mrow.kind == aegis::smenu::Kind::SLIDER) {
                        int cur_v = 0;
                        if (rid == "scale") cur_v = st.ui_scale_pct;
                        else if (rid == "cursor_speed") cur_v = st.cursor_speed;
                        else if (rid == "tv_margin") cur_v = st.ui_overscan;
                        else if (rid == "safe_margin") cur_v = st.access_safe_pct;
                        else if (rid == "volume") cur_v = st.audio_vol_pct;
                        else if (rid == "audio_in_vol") cur_v = mic_ctl.info.available ? mic_ctl.info.volume_pct : 0;
                        bar_pct = aegis::smenu::slider_pct(mrow.id, cur_v);
                    }
                    const int sw_w = px(46), bar_w = px(84), arrow_w = px(14);
                    const int ctl_w = as_switch ? sw_w : (bar_pct >= 0 ? bar_w : arrow_w);
                    const aegis::smenu::RowLayout RL = aegis::smenu::row_layout(rr.w, row_pad, row_gap, ctl_w,
                                                                                text_w(f_small, mrow.label), as_switch ? 0 : text_w(f_tiny, val));
                    aegis::blit_text(ren, f_small, mrow.label, aegis::TEXT, rr.x + row_pad, rr.y + px(10), false, {}, RL.label_max);
                    if (!as_switch && !val.empty()) {
                        Color vc = warn ? pal.primary : (sel ? pal.arcade : aegis::MUTED);
                        aegis::blit_text(ren, f_tiny, val, vc, rr.x + RL.val_x, rr.y + px(12), false, {}, RL.val_max);
                    }
                    const int cx = rr.x + RL.ctl_x;
                    if (as_switch) {
                        SDL_Rect trk{cx, rr.y + (rr.h - px(22)) / 2, sw_w, px(22)};
                        aegis::blit_rounded_box(ren, trk, px(11), v_on ? pal.arcade : Color{54, 60, 72, 240}, v_on ? pal.arcade : pal.border, 1, false);
                        SDL_Rect knob{v_on ? trk.x + trk.w - px(20) : trk.x + px(2), trk.y + px(2), px(18), px(18)};
                        aegis::blit_rounded_box(ren, knob, px(9), aegis::TEXT, aegis::TEXT, 0, false);
                    } else if (bar_pct >= 0) {
                        SDL_Rect trk{cx, rr.y + (rr.h - px(8)) / 2, bar_w, px(8)};
                        aegis::blit_rounded_box(ren, trk, px(4), Color{54, 60, 72, 240}, pal.border, 1, false);
                        if (bar_pct > 0) {
                            SDL_Rect fl{trk.x, trk.y, std::max(px(8), trk.w * bar_pct / 100), trk.h};
                            aegis::blit_rounded_box(ren, fl, px(4), pal.arcade, pal.arcade, 0, false);
                        }
                    } else {
                        aegis::blit_text(ren, f_small, ">", sel ? pal.arcade : aegis::MUTED, cx, rr.y + px(10));
                    }
                    row_y += px(48);
                }
                if (need_bar) {  // scroll bar: where the visible rows sit among all of them
                    SDL_Rect sb{right_x + right_w - px(6), my, px(6), set_vis * px(48) - px(6)};
                    aegis::blit_rounded_box(ren, sb, px(3), Color{54, 60, 72, 200}, Color{54, 60, 72, 200}, 0, false);
                    SDL_Rect th{sb.x, sb.y + sb.h * set_first / n_vis, sb.w, std::max(px(12), sb.h * set_vis / n_vis)};
                    aegis::blit_rounded_box(ren, th, px(3), pal.arcade, pal.arcade, 0, false);
                }
                {  // help line for the focused row and the "3/8" counter
                    const aegis::smenu::Row* hr = aegis::smenu::row_at(set_cat, set_focus == 1 ? settings_idx : (vis_rows.empty() ? 0 : vis_rows[0]));
                    const int hy = mr.y + mr.h - px(16) - help_h + px(6);
                    const std::string cnt = set_focus == 1 ? aegis::smenu::counter(set_cat, settings_idx, inst_hidden) : std::to_string(n_vis) + " opciones";
                    const int cw = text_w(f_tiny, cnt);
                    aegis::blit_text(ren, f_tiny, cnt, aegis::MUTED, right_x + right_w - cw, hy);
                    if (hr) aegis::blit_text(ren, f_tiny, hr->help, aegis::MUTED, right_x, hy, false, {}, right_w - cw - px(16));
                }
            } else if (modal == ModalKind::INSTALLER) {
                aegis::blit_text(ren, f_big, "Instalar Aegis OS en Disco Interno", aegis::TEXT, mx, my);
                my += px(40);
                std::string sub = st.install_boot_dev.empty()
                    ? "Origen protegido | Portal web: http://" + st.ip + ":8765/install"
                    : "Origen protegido (" + st.install_boot_dev + ") | http://" + st.ip + ":8765/install";
                aegis::blit_text(ren, f_tiny, sub, aegis::MUTED, mx, my);
                my += px(28);
                if (st.install_active || st.install_done || !st.install_err.empty()) {
                    Color stc = !st.install_err.empty() ? aegis::STREAM_RED : aegis::TEXT;
                    aegis::blit_text(ren, f_small, st.install_step, stc, mx, my);
                    my += px(34);
                    SDL_Rect bar{mx, my, modal_w - px(56), px(16)};
                    aegis::blit_rounded_box(ren, bar, px(8), aegis::PILL_BG, aegis::CARD_BORDER, 1, false);
                    int fw = std::max(px(16), (bar.w * std::min(100, std::max(0, st.install_percent))) / 100);
                    SDL_Rect fd{bar.x, bar.y, fw, bar.h};
                    aegis::blit_rounded_box(ren, fd, px(8), aegis::TEXT, aegis::TEXT, 0, false);
                    aegis::blit_text(ren, f_tiny, std::to_string(st.install_percent) + "% completado", aegis::TEXT, mx, my + px(26));
                    if (st.install_done) {
                        if (!st.install_warning.empty()) { // L-1: e.g. BIOS boot failed to install; the user must see it
                            aegis::blit_text(ren, f_tiny, "Aviso: " + st.install_warning, aegis::STREAM_RED, mx, my + px(54), false, {}, modal_w - px(56));
                            my += px(26);
                        }
                        aegis::blit_text(ren, f_tiny, "Pulsa Enter para cerrar", aegis::MUTED, mx, my + px(54));
                    }
                } else {
                    if (st.install_disks.empty()) {
                        aegis::blit_text(ren, f_small, "No se detectaron discos internos elegibles.", aegis::MUTED, mx, my);
                        my += px(46);
                    } else {
                        for (int di = 0; di < int(st.install_disks.size()) && di < 4; ++di) {
                            const auto& dk = st.install_disks[di];
                            bool sel = (di == install_idx);
                            SDL_Rect rr{mx, my, modal_w - px(56), px(44)};
                            Color bdc = (sel && install_confirm) ? aegis::STREAM_RED : (sel ? aegis::ARCADE_BLUE : aegis::CARD_BORDER);
                            aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : aegis::PILL_BG, bdc, sel ? 2 : 1, false);
                            hit_zones.push_back({rr, HZ_INSTALLER, di});
                            std::string lbl = dk.device + " - " + dk.model;
                            std::string rval = (sel && install_confirm) ? "CONFIRMAR BORRADO (Enter)"
                                               : dk.existing ? ("Ya tiene AegisOS " + dk.ex_version) : (dk.transport + " | " + dk.size_label);
                            aegis::blit_text(ren, f_small, lbl, aegis::TEXT, rr.x + px(14), rr.y + px(11), false, {}, rr.w - px(250));
                            aegis::blit_text(ren, f_tiny, rval, (sel && install_confirm) ? aegis::STREAM_RED : aegis::MUTED, rr.x + rr.w - px(236), rr.y + px(13), false, {}, px(224));
                            my += px(50);
                        }
                    }
                    int back_idx = int(st.install_disks.size());
                    SDL_Rect br{mx, my, modal_w - px(56), px(40)};
                    bool bsel = (install_idx == back_idx);
                    aegis::blit_rounded_box(ren, br, px(10), bsel ? Color{42, 48, 59, 240} : aegis::PILL_BG, bsel ? aegis::ARCADE_BLUE : aegis::CARD_BORDER, bsel ? 2 : 1, false);
                    hit_zones.push_back({br, HZ_INSTALLER, back_idx});
                    aegis::blit_text(ren, f_small, "Volver", aegis::TEXT, 0, 0, true, br);
                }
            } else if (modal == ModalKind::CUSTOMIZE) {
                aegis::blit_text(ren, f_big, "Instalador Universal de Apps", aegis::TEXT, mx, my);
                my += px(46);
                if (cust_stage == 1 || cust_stage == 2) {
                    const char* prompt1 = (cust_mode == 3 || cust_mode == 4) ? "Direccion del servidor:" : (cust_mode == 1) ? "Paquete TCZ (ej: vlc) o ruta .AppImage:" : ((cust_mode == 2) ? "URL de catalogo JSON:" : "URL de la pagina web:");
                    aegis::blit_text(ren, f_small, cust_stage == 1 ? prompt1 : "Nombre visible de la App:", aegis::TEXT, mx, my);
                    int tog_w = px(124);
                    SDL_Rect ibox{mx, my + px(36), modal_w - px(66) - tog_w, px(46)};
                    SDL_Rect kbtn{ibox.x + ibox.w + px(10), ibox.y, tog_w, px(46)};
                    aegis::blit_rounded_box(ren, ibox, px(12), aegis::PILL_BG, aegis::ARCADE_BLUE, 2, false);
                    aegis::blit_rounded_box(ren, kbtn, px(12), osk_open ? pal.arcade : aegis::PILL_BG, pal.arcade, 1, osk_open);
                    hit_zones.push_back({kbtn, HZ_OSK_TOGGLE, 0});
                    aegis::blit_text(ren, f_tiny, osk_open ? "Ocultar OSK" : "Teclado", osk_open ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, kbtn);
                    std::string val = (cust_stage == 1) ? cust_url : (cust_name.empty() ? "Auto..." : cust_name);
                    aegis::blit_text(ren, f_mid, val, aegis::TEXT, ibox.x + px(14), ibox.y + px(10), false, {}, ibox.w - px(24));
                    aegis::blit_text(ren, f_tiny, "Enter continuar  |  F2 Teclado  |  http://" + st.ip + ":8765/apps", aegis::MUTED, mx, my + px(96));
                } else {
                    std::vector<std::pair<std::string, std::string>> rows;
                    rows.push_back({"Instalar Web App por URL", "Auto-favicon"});
                    rows.push_back({"Instalar App Nativa (.tcz / .AppImage)", "Launcher"});
                    rows.push_back({"Importar Catalogo JSON por URL", "Lote de Apps"});
                    rows.push_back({"Importar Paquete Aegis desde USB", "Apps/BIOS/Config"});
                    rows.push_back({"Cambiar fondos desde navegador", "http://" + st.ip + ":8765/apps"});
                    rows.push_back({"Agregar apps de streaming", "Netflix, YouTube..."});  // 0.9.0 R3
                    rows.push_back({"Agregar Jellyfin", "Direccion del servidor"});
                    rows.push_back({"Agregar Plex", "Direccion del servidor"});
                    for (size_t i = 0; i < st.apps.size(); ++i) {
                        std::string vis = st.apps[i].hidden ? "[OCULTA] Enter: Ver" : "[Visible] Enter: Ocultar";
                        rows.push_back({std::to_string(i + 1) + ". " + st.apps[i].name, vis});
                    }
                    int max_vis = std::min(7, int(rows.size()));
                    int start_r = (custom_idx >= max_vis) ? (custom_idx - max_vis + 1) : 0;
                    for (int ri = 0; ri < max_vis; ++ri) {
                        int idx = start_r + ri;
                        SDL_Rect rr{mx, my, modal_w - px(56), px(42)};
                        bool sel = (idx == custom_idx);
                        aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : aegis::PILL_BG, sel ? pal.arcade : pal.border, sel ? 2 : 1, false);
                        hit_zones.push_back({rr, HZ_CUSTOM, idx});
                        aegis::blit_text(ren, f_small, rows[idx].first, aegis::TEXT, rr.x + px(12), rr.y + px(10), false, {}, rr.w - px(250));
                        aegis::blit_text(ren, f_tiny, rows[idx].second, sel ? aegis::TEXT : aegis::MUTED, rr.x + rr.w - px(234), rr.y + px(12), false, {}, px(222));
                        my += px(48);
                    }
                }
            } else if (modal == ModalKind::HARDWARE) {
                aegis::blit_text(ren, f_big, "Hardware y Conectividad", aegis::TEXT, mx, my);
                my += px(46);
                const char* htabs[] = {"Wi-Fi", "Bluetooth", "Audio y GPU"};
                int tw = (modal_w - px(56) - px(16)) / 3;
                for (int t = 0; t < 3; ++t) {
                    SDL_Rect tr{mx + t * (tw + px(8)), my, tw, px(34)};
                    bool sel = (t == hw_tab);
                    bool foc = (hw_idx < 0 && sel);
                    aegis::blit_rounded_box(ren, tr, tr.h / 2, sel ? aegis::ARCADE_BLUE : aegis::PILL_BG, foc ? aegis::TEXT : aegis::CARD_BORDER, foc ? 2 : 1, false);
                    hit_zones.push_back({tr, HZ_HW_TAB, t});
                    aegis::blit_text(ren, f_tiny, htabs[t], sel ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, tr);
                }
                my += px(46);
                if (hw_tab == 1 && !hw_wifi_prompt) {
                    // What the last scan / pair / connect did and what to do next (code from the daemon, text here).
                    aegis::padui::Fonts bf;
                    bf.small = f_small; bf.tiny = f_tiny;
                    const aegis::padui::BtText* bt_t = aegis::padui::bt_text(bt_pending.empty() ? st.bt_op_code : bt_pending);
                    if (bt_t) {
                        aegis::padui::draw_bt_band(ren, bf, bt_t, SDL_Rect{mx, my - px(6), modal_w - px(56), px(28)}, m.scale);
                        my += px(30);
                    }
                }
                if (hw_wifi_prompt) {
                    const bool typing_name = hw_hidden && hw_hidden_stage == 1;
                    aegis::blit_text(ren, f_small, typing_name ? std::string("Nombre de la red oculta") : "Clave Wi-Fi para: " + hw_wifi_ssid, aegis::TEXT, mx, my);
                    int tog_w = px(124);
                    SDL_Rect ibox{mx, my + px(36), modal_w - px(66) - tog_w, px(46)};
                    SDL_Rect kbtn{ibox.x + ibox.w + px(10), ibox.y, tog_w, px(46)};
                    aegis::blit_rounded_box(ren, ibox, px(12), aegis::PILL_BG, aegis::ARCADE_BLUE, 2, false);
                    aegis::blit_rounded_box(ren, kbtn, px(12), osk_open ? pal.arcade : aegis::PILL_BG, pal.arcade, 1, osk_open);
                    hit_zones.push_back({kbtn, HZ_OSK_TOGGLE, 0});
                    aegis::blit_text(ren, f_tiny, osk_open ? "Ocultar OSK" : "Teclado", osk_open ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, kbtn);
                    std::string stars = typing_name ? hw_wifi_ssid : std::string(hw_wifi_psk.size(), '*');
                    aegis::blit_text(ren, f_mid, stars.empty() ? "Usa el teclado o remoto..." : stars, aegis::TEXT, ibox.x + px(14), ibox.y + px(10), false, {}, ibox.w - px(24));
                    aegis::blit_text(ren, f_tiny, typing_name ? ("F2 Teclado  |  Enter seguir  |  http://" + st.ip + ":8765/hw") : ("F2 Teclado  |  Enter conectar  |  http://" + st.ip + ":8765/hw"), aegis::MUTED, mx, my + px(96));
                } else {
                    std::vector<std::pair<std::string, std::string>> rows;
                    if (hw_tab == 0) {
                        if (st.eth_connected) {
                            rows.push_back({"Cable Ethernet conectado (" + st.eth_iface + ")", st.eth_ip.empty() ? "Activo" : st.eth_ip});
                        }
                        rows.push_back({"Escanear redes Wi-Fi", st.wifi_available ? st.wifi_iface : "sin antena"});
                        if (st.wifi_connected) rows.push_back({"Desconectar " + st.wifi_ssid, st.wifi_ip});
                        for (const auto& n : st.wifi_nets) {
                            rows.push_back({n.ssid, std::to_string(n.signal_pct) + "% " + n.security + (n.connected ? " [OK]" : "")});
                        }
                        if (!st.wifi_available) rows.push_back({"Sin adaptador Wi-Fi (usa Ethernet o USB Wi-Fi)", ""});
                    } else if (hw_tab == 1) {
                        rows.push_back({st.bt_powered ? "Apagar Bluetooth" : "Encender Bluetooth", st.bt_available ? (st.bt_powered ? "ENCENDIDO" : "APAGADO") : "sin hardware"});
                        rows.push_back({"Buscar dispositivos Bluetooth", "5s scan"});
                        for (const auto& d : st.bt_devs) {
                            rows.push_back({d.name + " (" + d.mac + ")", d.connected ? "CONECTADO" : (d.paired ? "Emparejado" : "Disponible")});
                        }
                    } else {
                        rows.push_back({"Volumen de salida (Izq/Der o Enter)", std::to_string(st.audio_vol_pct) + "% (" + st.audio_backend + ")"});
                        for (const auto& s : st.audio_sinks) {
                            rows.push_back({s.label, s.is_default ? "ACTIVO" : upper_ascii(s.kind)});
                        }
                    }
                    int max_vis = std::min(5, int(rows.size()));
                    int start_r = (hw_idx >= max_vis) ? (hw_idx - max_vis + 1) : 0;
                    for (int ri = 0; ri < max_vis; ++ri) {
                        int idx = start_r + ri;
                        SDL_Rect rr{mx, my, modal_w - px(56), px(42)};
                        bool sel = (idx == hw_idx);
                        aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : aegis::PILL_BG, sel ? aegis::ARCADE_BLUE : aegis::CARD_BORDER, sel ? 2 : 1, false);
                        hit_zones.push_back({rr, HZ_HW_ROW, idx});
                        aegis::blit_text(ren, f_small, rows[idx].first, aegis::TEXT, rr.x + px(12), rr.y + px(10), false, {}, rr.w - px(190));
                        if (!rows[idx].second.empty()) {
                            aegis::blit_text(ren, f_tiny, rows[idx].second, sel ? aegis::TEXT : aegis::MUTED, rr.x + rr.w - px(170), rr.y + px(12), false, {}, px(158));
                        }
                        my += px(48);
                    }
                }
            } else if (modal == ModalKind::QUICK_DOCK) {
                aegis::blit_text(ren, f_big, st.arcade_active ? "Menu de Juego" : "Menu Rapido", st.arcade_active ? aegis::ARCADE_BLUE : aegis::STREAM_RED, mx, my);
                if (st.arcade_active && !st.arcade_title.empty()) {
                    aegis::blit_text(ren, f_tiny, st.arcade_title, aegis::MUTED, mr.x + mr.w - px(320), my + px(8), false, {}, px(290));
                } else if (st.app_active && !st.app_name.empty()) {
                    aegis::blit_text(ren, f_tiny, "En uso: " + st.app_name, aegis::MUTED, mr.x + mr.w - px(320), my + px(8), false, {}, px(290));
                }
                my += px(56);
                std::vector<std::string> qlabels;
                if (st.arcade_active) {
                    qlabels = {"Pausar / Reanudar", "Guardar Estado", "Cargar Estado", "Menu RetroArch", "Salir al Arcade", "Volver a TV"};
                } else {
                    qlabels = {
                        "Volver a Streaming",
                        "Ir a Zona Arcade",
                        st.app_active ? ("Cerrar " + st.app_name) : "Todas las Aplicaciones",
                        "Ajustes del Sistema",
                        "Estado del Sistema",
                        "Ayuda: Como se usa",
                        "Tamano de pantalla",
                        "Cerrar Menu"
                    };
                }
                for (int i = 0; i < int(qlabels.size()); ++i) {
                    SDL_Rect rr{mx, my, modal_w - px(56), px(46)};
                    bool last = (i == int(qlabels.size()) - 1);
                    aegis::Color bcol = (i == quick_idx) ? (last ? aegis::STREAM_RED : aegis::ARCADE_BLUE) : aegis::CARD_BORDER;
                    aegis::blit_rounded_box(ren, rr, px(12), i == quick_idx ? Color{42, 48, 59, 240} : aegis::PILL_BG, bcol, i == quick_idx ? 2 : 1, false);
                    hit_zones.push_back({rr, HZ_QUICK, i});
                    aegis::blit_text(ren, f_small, qlabels[i], aegis::TEXT, 0, 0, true, rr);
                    my += px(54);
                }
            } else if (modal == ModalKind::WEB_HINT) {
                aegis::blit_text(ren, f_big, "Gestor Web Arcade", aegis::ARCADE_BLUE, mx, my);
                char url[96];
                std::snprintf(url, sizeof(url), "http://%s:8765/arcade", st.ip.c_str());
                aegis::blit_text(ren, f_mid, url, aegis::TEXT, mx, my + px(54));
                SDL_Texture* qr_tex = cache.get_qr(st.qr_size, st.qr_bits, m.qr_box);
                if (qr_tex) {
                    SDL_Rect qdst{mr.x + (mr.w - m.qr_box) / 2, my + px(108), m.qr_box, m.qr_box};
                    SDL_RenderCopy(ren, qr_tex, nullptr, &qdst);
                }
                aegis::blit_text(ren, f_tiny, "Escanea para subir ROMs, BIOS o caratulas", aegis::MUTED, mx, mr.y + mr.h - px(44));
            } else if (modal == ModalKind::ROM_EXPLORER) {
                aegis::blit_text(ren, f_big, "Explorador e Importador de ROMs", aegis::TEXT, mx, my);
                char wurl[64];
                std::snprintf(wurl, sizeof(wurl), "Web: http://%s:8765/arcade", st.ip.c_str());
                aegis::blit_text(ren, f_tiny, wurl, pal.arcade, mr.x + mr.w - px(245), my + px(8));
                my += px(42);

                // 0.8.7: four buttons (Destino, Importar BIOS de esta carpeta, Importar ROMs y caratulas, Solo buscar
                // caratulas) and, while an import runs, a progress bar with what aegisd says (importui.hpp).
                const aegis::ImportProgressUI imp = aegis::parse_import_progress(st.import_progress_json);
                const bool importing = st.arcade_importing || imp.active;
                // 0.9.0 R3: two rows of equal cells (r3tv.hpp). Row 1: Destino | Importar ROMs. Row 2: BIOS | Caratulas | Elegir consola.
                const size_t unc_n = aegis::r3::unclassified_of(st).size();
                const bool has_unc = unc_n > 0;
                std::string dest_lbl = "Destino: Disco Principal";
                if (exp_dest_idx >= 0 && exp_dest_idx < int(exp_vols.size())) {
                    const auto& dv = exp_vols[exp_dest_idx];
                    dest_lbl = "Destino: " + dv.label + " (" + std::to_string(dv.free_mb) + " MB)";
                }
                const aegis::r3::ExplorerBtns eb = aegis::r3::explorer_buttons(mx, my, modal_w - px(56), px(34), px(8), has_unc);
                SDL_Rect r_dest{eb.dest.x, eb.dest.y, eb.dest.w, eb.dest.h};
                SDL_Rect r_imp{eb.imp.x, eb.imp.y, eb.imp.w, eb.imp.h};
                SDL_Rect r_bios{eb.bios.x, eb.bios.y, eb.bios.w, eb.bios.h};
                SDL_Rect r_scr{eb.scrape.x, eb.scrape.y, eb.scrape.w, eb.scrape.h};
                aegis::blit_rounded_box(ren, r_dest, px(9), exp_focus == 2 ? Color{42, 48, 59, 240} : pal.pill_bg, exp_focus == 2 ? pal.arcade : pal.border, exp_focus == 2 ? 2 : 1, false);
                aegis::blit_rounded_box(ren, r_bios, px(9), exp_focus == 5 ? pal.arcade : pal.pill_bg, exp_focus == 5 ? aegis::TEXT : pal.border, exp_focus == 5 ? 2 : 1, exp_focus == 5);
                aegis::blit_rounded_box(ren, r_imp, px(9), exp_focus == 3 ? pal.arcade : Color{42, 48, 59, 235}, exp_focus == 3 ? aegis::TEXT : pal.arcade, exp_focus == 3 ? 2 : 1, true);
                aegis::blit_rounded_box(ren, r_scr, px(9), exp_focus == 4 ? pal.arcade : pal.pill_bg, exp_focus == 4 ? aegis::TEXT : pal.border, exp_focus == 4 ? 2 : 1, exp_focus == 4);
                hit_zones.push_back({r_dest, HZ_EXP_DEST, 0});
                hit_zones.push_back({r_bios, HZ_EXP_BIOS, 0});
                hit_zones.push_back({r_imp, HZ_EXP_IMPORT, 0});
                hit_zones.push_back({r_scr, HZ_EXP_SCRAPE, 0});
                aegis::blit_text(ren, f_tiny, dest_lbl, aegis::TEXT, r_dest.x + px(10), r_dest.y + px(8), false, {}, r_dest.w - px(20));
                aegis::blit_text(ren, f_tiny, "Importar BIOS de esta carpeta", exp_focus == 5 ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, r_bios);
                aegis::blit_text(ren, f_tiny, importing ? "Cancelar importacion" : "Importar ROMs y caratulas", exp_focus == 3 ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, r_imp);
                aegis::blit_text(ren, f_tiny, st.arcade_scraping ? "Cancelar busqueda" : "Solo buscar caratulas", exp_focus == 4 ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, r_scr);
                if (has_unc) {
                    SDL_Rect r_asg{eb.assign.x, eb.assign.y, eb.assign.w, eb.assign.h};
                    aegis::blit_rounded_box(ren, r_asg, px(9), exp_focus == 6 ? aegis::WARN_AMBER : pal.pill_bg, exp_focus == 6 ? aegis::TEXT : aegis::WARN_AMBER, exp_focus == 6 ? 2 : 1, exp_focus == 6);
                    hit_zones.push_back({r_asg, HZ_EXP_ASSIGN, 0});
                    aegis::blit_text(ren, f_tiny, "Elegir consola (" + std::to_string(unc_n) + ")", exp_focus == 6 ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, r_asg);
                }
                my += eb.used_h + px(10);

                if (aegis::import_bar_visible(imp)) {
                    const int bw = modal_w - px(56);
                    aegis::blit_text(ren, f_tiny, aegis::import_progress_line(imp), imp.errors > 0 ? aegis::WARN_AMBER : aegis::TEXT, mx, my, false, {}, bw);
                    SDL_Rect bar{mx, my + px(20), bw, px(8)};
                    aegis::blit_rounded_box(ren, bar, px(4), pal.pill_bg, pal.border, 1, false);
                    const int fw = int(bw * aegis::import_fraction(imp));
                    if (fw > px(8)) aegis::blit_rounded_box(ren, SDL_Rect{bar.x, bar.y, fw, bar.h}, px(4), imp.phase == "listo" ? aegis::OK_GREEN : pal.arcade, imp.phase == "listo" ? aegis::OK_GREEN : pal.arcade, 0, false);
                    my += px(34);
                    if (!imp.active && imp.has_bios) {
                        for (const auto& bl : aegis::bios_result_lines(imp)) {
                            aegis::blit_text(ren, f_tiny, bl, aegis::MUTED, mx, my, false, {}, bw);
                            my += px(20);
                        }
                    }
                } else {
                    std::string pshow = st.arcade_importing
                        ? "Importando ROMs / extrayendo imagen en segundo plano..."
                        : (st.arcade_scraping
                            ? ("Scraper (" + std::to_string(st.scrape_done) + "/" + std::to_string(st.scrape_total) + "): " + st.scrape_current + " | Nuevas: " + std::to_string(st.scrape_downloaded))
                            : (exp_summary.empty() ? ("Origen: " + exp_path) : exp_summary));
                    aegis::blit_text(ren, f_tiny, pshow, (st.arcade_importing || st.arcade_scraping || !exp_summary.empty()) ? aegis::OK_GREEN : aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                    my += px(24);
                }
                int side_w = px(236);
                int right_x = mx + side_w + px(16);
                int right_w = mr.x + mr.w - px(28) - right_x;
                // 0.9.0 R3: the buttons now take 2 rows, so the lists show only the rows that fit under them (at least 2)
                const int exp_fit = std::clamp((mr.y + mr.h - px(14) - my) / px(44), 2, 7);
                for (int vi = 0; vi < int(exp_vols.size()) && vi < exp_fit; ++vi) {
                    const auto& v = exp_vols[vi];
                    SDL_Rect vr{mx, my + vi * px(46), side_w, px(40)};
                    bool sel = (vi == exp_vol_idx);
                    bool foc = (sel && exp_focus == 0);
                    aegis::blit_rounded_box(ren, vr, px(9), sel ? Color{42, 48, 59, 240} : pal.pill_bg, foc ? aegis::TEXT : (sel ? pal.arcade : pal.border), foc ? 2 : 1, false);
                    hit_zones.push_back({vr, HZ_EXP_VOL, vi});
                    std::string vtag = (v.removable ? "[USB] " : "") + v.label;
                    aegis::blit_text(ren, f_tiny, vtag, aegis::TEXT, vr.x + px(10), vr.y + px(5), false, {}, vr.w - px(20));
                    aegis::blit_text(ren, f_tiny, v.size_label + " | " + std::to_string(v.free_mb) + " MB", aegis::MUTED, vr.x + px(10), vr.y + px(21), false, {}, vr.w - px(20));
                }

                bool has_up = (!exp_path.empty() && exp_path != "/");
                int total_rows = int(exp_entries.size()) + (has_up ? 1 : 0);
                int max_vis = std::min(exp_fit, total_rows);
                int start_r = (exp_row >= max_vis) ? (exp_row - max_vis + 1) : 0;
                for (int ri = 0; ri < max_vis; ++ri) {
                    int ridx = start_r + ri;
                    SDL_Rect er{right_x, my + ri * px(44), right_w, px(38)};
                    bool foc = (exp_focus == 1 && ridx == exp_row);
                    aegis::blit_rounded_box(ren, er, px(9), foc ? Color{42, 48, 59, 242} : pal.pill_bg, foc ? pal.arcade : pal.border, foc ? 2 : 1, false);
                    hit_zones.push_back({er, HZ_EXP_ROW, ridx});
                    std::string rname, rtag;
                    if (has_up && ridx == 0) {
                        rname = ".. (Subir carpeta)";
                        rtag = "Atras";
                    } else {
                        const auto& ent = exp_entries[ridx - (has_up ? 1 : 0)];
                        rname = ent.name;
                        if (ent.is_dir) rtag = "[Carpeta]";
                        else if (!ent.detected_sys.empty()) rtag = "[" + upper_ascii(ent.detected_sys) + "]";
                        else if (ent.kind == "archive") rtag = "[PACK]";
                        else rtag = "Archivo";
                    }
                    aegis::blit_text(ren, f_tiny, rname, aegis::TEXT, er.x + px(12), er.y + px(10), false, {}, er.w - px(130));
                    aegis::blit_text(ren, f_tiny, rtag, foc ? pal.arcade : aegis::MUTED, er.x + er.w - px(112), er.y + px(10), false, {}, px(100));
                }
                if (total_rows == 0) {
                    aegis::blit_text(ren, f_small, "Carpeta vacia o volumen no legible.", aegis::MUTED, right_x, my + px(12));
                }
            } else if (modal == ModalKind::CONTEXT_MENU) {
                aegis::blit_text(ren, f_big, ctx_is_game ? ctx_title : ctx_app_name, ctx_is_game ? aegis::ARCADE_BLUE : aegis::STREAM_RED, mx, my, false, {}, modal_w - px(56));
                std::string sub_info = ctx_is_game
                    ? ("Sistema: " + upper_ascii(ctx_sys) + "  |  Nucleo: " + friendly_core(ctx_core) + "  |  ROM: " + ctx_file)
                    : ("App ID: " + ctx_app_id + (ctx_app_custom ? " (Personalizada)" : "") + (ctx_app_hidden ? " [Oculta]" : ""));
                aegis::blit_text(ren, f_tiny, sub_info, aegis::MUTED, mx, my + px(38), false, {}, modal_w - px(56));
                my += px(76);
                std::vector<std::pair<std::string, std::string>> rows;
                if (ctx_is_game) {
                    bool is_fav = false;
                    std::string fkey = ctx_sys + ":" + ctx_file;
                    for (const auto& f : st.favorites) if (f == fkey) { is_fav = true; break; }
                    rows.push_back({"Jugar Ahora", ""});
                    rows.push_back({is_fav ? "Quitar de Favoritos" : "Agregar a Favoritos", is_fav ? "SI" : "NO"});
                    if (ctx_sys == "arcade" || ctx_sys == "neogeo") {
                        rows.push_back({"Cambiar Nucleo (Enter / Izq / Der)", friendly_core(ctx_core)});
                    }
                    rows.push_back({"Ajustes de este juego", "Imagen, guardado, retardo"});
                    rows.push_back({"Controles de este juego", "Cambiar botones"});
                    rows.push_back({"Eliminar ROM del disco", ctx_confirm_del ? "CONFIRMAR BORRADO" : "Archivo"});
                } else {
                    rows.push_back({"Abrir Aplicacion", ""});
                    rows.push_back({ctx_app_hidden ? "Mostrar en Pantalla Inicio" : "Ocultar de Pantalla Inicio", ctx_app_hidden ? "Oculta" : "Visible"});
                    rows.push_back({ctx_app_custom ? "Eliminar Web App" : "Ordenar / Personalizar Apps", ""});
                }
                for (int i = 0; i < int(rows.size()); ++i) {
                    SDL_Rect rr{mx, my, modal_w - px(56), px(48)};
                    bool sel = (i == ctx_idx);
                    bool warn = ctx_is_game && ctx_confirm_del && (i == int(rows.size()) - 1);
                    Color bdc = warn ? aegis::STREAM_RED : (sel ? (ctx_is_game ? pal.arcade : pal.primary) : pal.border);
                    aegis::blit_rounded_box(ren, rr, px(12), sel ? Color{42, 48, 59, 244} : pal.pill_bg, bdc, sel ? 2 : 1, false);
                    hit_zones.push_back({rr, HZ_CTX_ROW, i});
                    aegis::blit_text(ren, f_small, rows[i].first, aegis::TEXT, rr.x + px(14), rr.y + px(12), false, {}, rr.w - px(210));
                    if (!rows[i].second.empty()) {
                        aegis::blit_text(ren, f_tiny, rows[i].second, warn ? aegis::STREAM_RED : (sel ? pal.arcade : aegis::MUTED), rr.x + rr.w - px(190), rr.y + px(14), false, {}, px(178));
                    }
                    my += px(56);
                }
            } else if (modal == ModalKind::SETUP_WIZARD) {
                char sthdr[64];
                std::snprintf(sthdr, sizeof(sthdr), "Asistente Inicial Aegis OS  (Paso %d de 5)", wiz_step + 1);
                aegis::blit_text(ren, f_big, sthdr, aegis::TEXT, mx, my);
                my += px(46);
                std::vector<std::pair<std::string, std::string>> wrows;
                const aegis::wiz::Kind wk = aegis::wiz::kind_of(wiz_step);  // 0.9.0 (A#20): language, fit, network, pads, QR
                if (wk == aegis::wiz::Kind::LANG) {
                    aegis::blit_text(ren, f_small, "Paso 1: Idioma", pal.arcade, mx, my);
                    my += px(32);
                    aegis::blit_text(ren, f_tiny, "Elige el idioma de la pantalla. Se puede cambiar despues en Ajustes.", aegis::MUTED, mx, my);
                    my += px(36);
                    wrows = {
                        {"Idioma / Language", st.lang == "en" ? "English" : "Espanol"},
                        {"Siguiente: Ajustar a la pantalla", "Paso 2 >"},
                    };
                } else if (wk == aegis::wiz::Kind::PADS) {
                    aegis::blit_text(ren, f_small, "Paso 4: Mandos", pal.arcade, mx, my);
                    my += px(32);
                    const int n_pads = pads_ui.physical_count();
                    const int n_unknown = pads_ui.unknown_count();
                    std::string pad_line = n_pads == 0 ? std::string("No hay mandos conectados. Puedes usar el celular o el teclado.")
                                         : (n_unknown > 0 ? std::string("Mandos que la TV no conoce: ") + std::to_string(n_unknown)
                                                          : std::string("Mandos conectados: ") + std::to_string(n_pads));
                    aegis::blit_text(ren, f_tiny, pad_line, n_unknown > 0 ? pal.primary : aegis::MUTED, mx, my);
                    my += px(26);
                    aegis::blit_text(ren, f_tiny, n_unknown > 0 ? "Mapealos para que los botones funcionen bien."
                                                                : "Si un boton no hace lo que debe, mapea el mando.",
                                     aegis::MUTED, mx, my);
                    my += px(36);
                    wrows = {
                        {"Mapear o revisar mandos", n_unknown > 0 ? "Hace falta" : "Abrir"},
                        {"Siguiente: Control remoto con el celular", "Paso 5 >"},
                    };
                } else if (wk == aegis::wiz::Kind::NET) {
                    aegis::blit_text(ren, f_small, "Paso 3: Red Wi-Fi, Ethernet y Audio", pal.arcade, mx, my);
                    my += px(32);
                    std::string net_s = st.eth_connected
                        ? ("Ethernet " + st.eth_iface + " (" + st.eth_ip + ")")
                        : (st.wifi_connected ? (st.wifi_ssid + " (" + st.wifi_ip + ")") : ("IP: " + st.ip));
                    aegis::blit_text(ren, f_tiny, "Red: " + net_s + "  |  BT: " + (st.bt_powered ? "Activo" : "Apagado"), aegis::MUTED, mx, my);
                    my += px(36);
                    wrows = {
                        {"Configurar Wi-Fi / Bluetooth / Audio", "Abrir"},
                        {"Siguiente: Mandos", "Paso 4 >"},
                    };
                } else if (wk == aegis::wiz::Kind::FIT) {
                    aegis::blit_text(ren, f_small, "Paso 2: Ajustar a la pantalla", pal.arcade, mx, my);
                    my += px(32);
                    aegis::blit_text(ren, f_tiny, "Si ves cortados los bordes de la imagen, aqui lo arreglas con una pantalla de prueba.", aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                    my += px(36);
                    wrows = {
                        {"Abrir la pantalla de prueba", std::to_string(aegis::fit::shown_pct(st.access_safe_pct, st.ui_overscan)) + "%"},
                        {"Siguiente: Red", "Paso 3 >"},
                    };
                } else {
                    aegis::blit_text(ren, f_small, "Paso 5: Listo. Control remoto con el celular", pal.arcade, mx, my);
                    my += px(30);
                    // Two QR codes. 1: the APK download (only the server's apk_qr_* opens the APK file; the plain
                    // qr_bits opens the home page). 2: the pairing address "<ip>:<port>"; the PIN is not inside it,
                    // it is written below. Without a QR from the server, the address is written instead.
                    const bool has_apk_qr = st.apk_qr_size >= 21 && !st.apk_qr_bits.empty();
                    const bool has_pair_qr = st.pair_qr_size >= 21 && !st.pair_qr_bits.empty();
                    const int col_w = (modal_w - px(56)) / 2;
                    const int col2_x = mx + col_w;
                    aegis::blit_text(ren, f_tiny, "1. Instala la app", aegis::TEXT, mx, my, false, {}, col_w - px(12));
                    aegis::blit_text(ren, f_tiny, "2. Conecta el celular", aegis::TEXT, col2_x, my, false, {}, col_w - px(12));
                    if (has_apk_qr) aegis::blit_text(ren, f_tiny, "Escanea para bajar AegisRemote.apk", aegis::MUTED, mx, my + px(18), false, {}, col_w - px(12));
                    if (has_pair_qr) aegis::blit_text(ren, f_tiny, "Escanea con la app para conectar", aegis::MUTED, col2_x, my + px(18), false, {}, col_w - px(12));
                    const int qy = my + px(42);
                    // 0.8.7: the QR is as big as the box allows (180 px or more when it fits); the address goes under it.
                    const aegis::QrLayout ql = aegis::wizard_qr_layout(qy, mr.y + mr.h, col_w, m.scale, 3);
                    const int qs = ql.qs;
                    if (SDL_Texture* qa = has_apk_qr ? cache.get_qr(st.apk_qr_size, st.apk_qr_bits, qs) : nullptr) {
                        SDL_Rect qd{mx, qy, qs, qs};
                        SDL_RenderCopy(ren, qa, nullptr, &qd);
                    }
                    if (SDL_Texture* qp = has_pair_qr ? cache.get_qr(st.pair_qr_size, st.pair_qr_bits, qs) : nullptr) {
                        SDL_Rect qd{col2_x, qy, qs, qs};
                        SDL_RenderCopy(ren, qp, nullptr, &qd);
                    }
                    const std::string apk_addr = !st.apk_url.empty() ? st.apk_url
                                                                    : ("http://" + st.ip + ":" + std::to_string(st.http_port > 0 ? st.http_port : 8765) + "/AegisRemote.apk");
                    const std::string pair_addr = aegis::pair_host(st.pair_url, st.ip) + ":" + std::to_string(st.tcp_port > 0 ? st.tcp_port : 8766);
                    const int ty1 = has_apk_qr ? ql.text_y : qy;
                    const int ty2 = has_pair_qr ? ql.text_y : qy;
                    if (!has_apk_qr) aegis::blit_text(ren, f_tiny, "Escribe esta direccion en el navegador del celular:", aegis::MUTED, mx, qy, false, {}, col_w - px(12));
                    aegis::blit_text(ren, f_tiny, apk_addr, pal.arcade, mx, has_apk_qr ? ty1 : qy + px(22), false, {}, col_w - px(12));
                    if (!has_pair_qr) aegis::blit_text(ren, f_tiny, "Direccion de la TV en la app:", aegis::MUTED, col2_x, qy, false, {}, col_w - px(12));
                    aegis::blit_text(ren, f_tiny, pair_addr, pal.arcade, col2_x, has_pair_qr ? ty2 : qy + px(22), false, {}, col_w - px(12));
                    aegis::blit_text(ren, f_mid, "PIN " + st.pin, pal.arcade, col2_x, has_pair_qr ? ql.pin_y : qy + px(48), false, {}, col_w - px(12));
                    my = std::max(ql.end_y, qy + px(80));
                    aegis::blit_text(ren, f_tiny, has_pair_qr ? "Con la camara abre el enlace del QR 2. Si no, escribe la direccion y el PIN en la app." : "Sin QR: la TV no tiene una direccion de red local. Conecta el Wi-Fi o el cable, o escribe la direccion y el PIN en la app.", aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                    my += px(30);
                    wrows = {
                        {"Finalizar y Comenzar", "Listo"},
                        {"Volver al Paso 4", "< Atras"},
                        {"Omitir Asistente e ir al Inicio", "Saltar"},
                    };
                }
                for (int i = 0; i < int(wrows.size()); ++i) {
                    SDL_Rect rr{mx, my, modal_w - px(56), px(44)};
                    bool sel = (i == wiz_btn);
                    aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 242} : pal.pill_bg, sel ? pal.arcade : pal.border, sel ? 2 : 1, sel);
                    hit_zones.push_back({rr, HZ_WIZ_BTN, i});
                    aegis::blit_text(ren, f_small, wrows[i].first, aegis::TEXT, rr.x + px(14), rr.y + px(10), false, {}, rr.w - px(160));
                    if (!wrows[i].second.empty()) {
                        aegis::blit_text(ren, f_tiny, wrows[i].second, sel ? pal.arcade : aegis::MUTED, rr.x + rr.w - px(142), rr.y + px(12), false, {}, px(130));
                    }
                    my += px(52);
                }            } else if (modal == ModalKind::PENDING && !st.pending.empty()) {
                const aegis::PendingItem& pi = st.pending[0];
                aegis::blit_text(ren, f_big, "Paquete listo para instalar", aegis::TEXT, mx, my);
                my += px(50);
                aegis::blit_text(ren, f_small, pi.name.empty() ? std::string("Sin nombre") : pi.name, pal.arcade, mx, my, false, {}, modal_w - px(56));
                my += px(32);
                aegis::blit_text(ren, f_tiny, "Origen: " + pi.source, aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                my += px(28);
                aegis::blit_text(ren, f_tiny, pi.summary, aegis::TEXT, mx, my, false, {}, modal_w - px(56));
                my += px(34);
                aegis::blit_text(ren, f_tiny, "No se instala nada hasta que aceptes. Solo acepta paquetes de gente de confianza.", aegis::STREAM_RED, mx, my, false, {}, modal_w - px(56));
                my += px(40);
                const char* prow[3] = {"Aceptar e instalar", "Rechazar", "Decidir mas tarde"};
                for (int i = 0; i < 3; ++i) {
                    SDL_Rect rr{mx, my, modal_w - px(56), px(44)};
                    bool sel = (i == pend_btn);
                    aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 242} : pal.pill_bg, sel ? pal.arcade : pal.border, sel ? 2 : 1, sel);
                    hit_zones.push_back({rr, HZ_PEND_BTN, i});
                    aegis::blit_text(ren, f_small, prow[i], aegis::TEXT, rr.x + px(14), rr.y + px(10), false, {}, rr.w - px(28));
                    my += px(52);
                }
            } else if (modal == ModalKind::DISPLAY_CONFIRM) {
                aegis::blit_text(ren, f_big, "Mantener esta configuracion de pantalla?", aegis::TEXT, mx, my);
                my += px(54);
                aegis::blit_text(ren, f_small, "Si no ves bien esta imagen, no hagas nada: volvera sola a la anterior.", aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                my += px(40);
                aegis::blit_text(ren, f_mid, "Vuelve sola en " + std::to_string(std::max(0, disp.revert_in_sec)) + " s", pal.arcade, mx, my);
                my += px(54);
                const char* drow[2] = {"Mantener", "Volver a la anterior"};
                for (int i = 0; i < 2; ++i) {
                    SDL_Rect rr{mx, my, modal_w - px(56), px(44)};
                    bool sel = (i == disp_btn);
                    aegis::blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 242} : pal.pill_bg, sel ? pal.arcade : pal.border, sel ? 2 : 1, sel);
                    hit_zones.push_back({rr, HZ_DISP_BTN, i});
                    aegis::blit_text(ren, f_small, drow[i], aegis::TEXT, rr.x + px(14), rr.y + px(10), false, {}, rr.w - px(28));
                    my += px(52);
                }
            } else if (modal == ModalKind::PAD_WIZARD) {
                static const char* const kStepNames[4] = {"ACEPTAR (elegir)", "ATRAS (volver)", "CAMBIAR MODO (Streaming / Arcade)", "MENU (dock rapido)"};
                int step = std::clamp(padw_step, 0, 3);
                aegis::blit_text(ren, f_big, "Configura los botones de tu mando", aegis::TEXT, mx, my);
                my += px(56);
                aegis::blit_text(ren, f_small, "Paso " + std::to_string(step + 1) + " de 4", pal.arcade, mx, my);
                my += px(40);
                aegis::blit_text(ren, f_mid, std::string("Pulsa el boton para: ") + kStepNames[step], aegis::TEXT, mx, my, false, {}, modal_w - px(56));
                my += px(60);
                for (int i = 0; i < 4; ++i) {
                    int num = (i == 0) ? st.pad_accept : (i == 1) ? st.pad_back : (i == 2) ? st.pad_mode : st.pad_menu;
                    std::string line = std::string(i < step ? "[hecho] " : (i == step ? "[ahora] " : "[ ]     ")) + kStepNames[i];
                    if (i < step) line += "  ->  " + aegis::pad_button_name(active_family, num);
                    aegis::blit_text(ren, f_small, line, i == step ? pal.arcade : aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                    my += px(34);
                }
                my += px(16);
                aegis::blit_text(ren, f_tiny, "Si repites un boton, las dos acciones se intercambian. Esc o 20 s sin pulsar cancela.", aegis::MUTED, mx, my, false, {}, modal_w - px(56));
            } else if (modal == ModalKind::PADS) {
                aegis::padui::Fonts pf;
                pf.big = f_big; pf.mid = f_mid; pf.small = f_small; pf.tiny = f_tiny;
                long long pads_ms = std::chrono::duration_cast<std::chrono::milliseconds>(now - start_ts).count();
                aegis::padui::draw(ren, pads_ui, pf, mr, m.scale, pads_ms, [&](SDL_Rect r, int i) {
                    hit_zones.push_back({r, HZ_PADS, i});
                });
            } else if (modal == ModalKind::BACKUP) {
                aegis::backupui::Fonts bf;
                bf.big = f_big; bf.mid = f_mid; bf.small = f_small; bf.tiny = f_tiny;
                aegis::backupui::draw(ren, backup_ui, bf, mr, m.scale, [&](SDL_Rect r, int i) {
                    hit_zones.push_back({r, HZ_BACKUP, i});
                });
            } else if (modal == ModalKind::ADV && adv_page) {
                aegis::advui::Fonts af;
                af.big = f_big; af.mid = f_mid; af.small = f_small; af.tiny = f_tiny;
                aegis::advui::draw(ren, *adv_page, af, mr, m.scale, [&](SDL_Rect r, int i) {
                    hit_zones.push_back({r, HZ_ADV, i});
                });
                if (adv_page->pop.open) {
                    hit_zones.clear();  // 0.8.5: the list is on top: only its rows take the mouse
                    aegis::advui::draw_choice(ren, adv_page->pop, af, width, height, m.scale, [&](SDL_Rect r, int i) {
                        hit_zones.push_back({r, HZ_CHOICE, i});
                    });
                }
            } else if (modal == ModalKind::UPDATE) {
                aegis::updateui::Fonts uf;
                uf.big = f_big; uf.mid = f_mid; uf.small = f_small; uf.tiny = f_tiny;
                aegis::updateui::draw(ren, update_ui, uf, mr, m.scale, [&](SDL_Rect r, int i) {
                    hit_zones.push_back({r, HZ_UPDATE, i});
                });
            } else if (modal == ModalKind::HEALTH) {
                int real_pads = 0;
                for (int pi = 0; pi < SDL_NumJoysticks(); ++pi) {
                    const char* pn = SDL_JoystickNameForIndex(pi);
                    if (pn && std::strncmp(pn, "Aegis Virtual Pad", 17) != 0) ++real_pads;
                }
                std::vector<aegis::HealthItem> hl = aegis::build_health(st, real_pads);
                int worst = aegis::health_worst(hl);
                aegis::blit_text(ren, f_big, "Estado del Sistema", aegis::TEXT, mx, my);
                my += px(46);
                aegis::blit_text(ren, f_small, worst == 0 ? "Todo bien: tu equipo esta listo" : "Hay cosas por revisar",
                                 worst == 0 ? aegis::OK_GREEN : (worst == 1 ? aegis::GOLD_FAV : aegis::STREAM_RED), mx, my);
                my += px(36);
                for (const auto& h : hl) {
                    aegis::Color dot = h.level == 0 ? aegis::OK_GREEN : (h.level == 1 ? aegis::GOLD_FAV : aegis::STREAM_RED);
                    SDL_Rect dr{mx, my + px(5), px(14), px(14)};
                    aegis::blit_rounded_box(ren, dr, px(7), dot, dot, 1, false);
                    aegis::blit_text(ren, f_small, h.label, aegis::TEXT, mx + px(26), my);
                    aegis::blit_text(ren, f_tiny, h.detail, h.level == 0 ? aegis::MUTED : dot, mx + px(250), my + px(3), false, {}, modal_w - px(300));
                    my += px(h.level == 0 ? 30 : 24);
                    if (h.level != 0 && !h.advice.empty()) {
                        aegis::blit_text(ren, f_tiny, h.advice, aegis::MUTED, mx + px(26), my, false, {}, modal_w - px(80));
                        my += px(26);
                    }
                }
                aegis::blit_text(ren, f_tiny, "Pulsa cualquier boton para cerrar", aegis::MUTED, mx, mr.y + mr.h - px(40));
            } else if (modal == ModalKind::HELP) {
                const aegis::PadFamily hf = pad_in_use ? active_family : aegis::PadFamily::XBOX;
                aegis::blit_text(ren, f_big, "Ayuda: Como se usa", aegis::TEXT, mx, my);
                my += px(50);
                const std::string help_lines[] = {
                    "Mover: palanca izquierda o cruceta",
                    "Aceptar: " + aegis::pad_button_name(hf, st.pad_accept),
                    "Atras: " + aegis::pad_button_name(hf, st.pad_back),
                    "Cambiar Streaming / Arcade: " + aegis::pad_button_name(hf, st.pad_mode),
                    "Menu rapido: " + aegis::pad_button_name(hf, st.pad_menu),
                    "Ajustes: icono de engranaje (arriba) o tecla S",
                    "En un juego, el boton de Menu abre guardar, cargar y salir",
                    "Salir de un juego: Select + Start, o manten Start 2 segundos",
                    "Boton Guia: abre el Menu rapido",
                    "LB / RB: saltar pagina, pestana o categoria | Select: esta ayuda",
                    "Mantener cruceta o palanca repite | Ctrl+V pega texto",
                    "Web apps: palanca derecha baja, RT / LT = pagina, R3 final, L3 inicio",
                    "Celular: escanea el QR de Inicio e instala AegisRemote",
                    "Mandos, jugadores y Bluetooth: Ajustes > Conectividad y Audio",
                    "Si algo falla: Ajustes > Sistema y Energia > Guardar Diagnostico",
                };
                int kn = 0;  // 0.8.1: the keyboard (keymap.hpp)
                const char* const* kl = aegis::keymap::help_lines(&kn);
                const int n_main = int(sizeof(help_lines) / sizeof(help_lines[0]));
                // 0.9.0 R4-b: every line must show. Roomy screen: as before. Tight: all lines small. Tighter: two columns.
                const int avail = mr.y + mr.h - px(70) - my;
                const int total = n_main + kn;
                if (n_main * px(31) + kn * px(24) <= avail) {
                    for (const auto& hl : help_lines) {
                        aegis::blit_text(ren, f_small, hl, aegis::TEXT, mx, my, false, {}, modal_w - px(56));
                        my += px(31);
                    }
                    for (int i = 0; i < kn; ++i) {
                        aegis::blit_text(ren, f_tiny, kl[i], aegis::MUTED, mx, my, false, {}, modal_w - px(56));
                        my += px(24);
                    }
                } else {
                    const bool two_cols = total * px(21) > avail;
                    const int rows = two_cols ? (total + 1) / 2 : total;
                    const int col_w = two_cols ? (modal_w - px(56)) / 2 : modal_w - px(56);
                    for (int i = 0; i < total; ++i) {
                        const std::string& tx = (i < n_main) ? help_lines[i] : std::string(kl[i - n_main]);
                        const int cx = mx + (two_cols && i >= rows ? col_w + px(8) : 0);
                        const int cy = my + (i % rows) * px(21);
                        aegis::blit_text(ren, f_tiny, tx, i < n_main ? aegis::TEXT : aegis::MUTED, cx, cy, false, {}, col_w - px(8));
                    }
                }
                aegis::blit_text(ren, f_tiny, "Pulsa cualquier boton para cerrar", aegis::MUTED, mx, mr.y + mr.h - px(40));
            }
        }

        bool typing_now = ((modal == ModalKind::HARDWARE && hw_wifi_prompt) || (modal == ModalKind::CUSTOMIZE && cust_stage > 0) || (modal == ModalKind::NONE && mode == ScreenMode::ARCADE_GAMES && rom_search_active));
        if (osk_open && typing_now) {
            int osk_w = std::min(width - px(48), px(820));
            int osk_h = px(228);
            SDL_Rect oroot{(width - osk_w) / 2, height - osk_h - px(52), osk_w, osk_h};
            aegis::blit_rounded_box(ren, oroot, px(16), Color{42, 48, 59, 248}, pal.arcade, 2, true);
            int pad_x = px(14);
            int row_h = px(38);
            int gap_y = px(5);
            int gap_x = px(5);
            for (int r = 0; r < 5; ++r) {
                int cnt = std::max(1, aegis::osk::row_count(osk_board.page, r));
                int avail_w = oroot.w - pad_x * 2 - gap_x * (cnt - 1);
                int kw = avail_w / cnt;
                int ry = oroot.y + px(10) + r * (row_h + gap_y);
                for (int c = 0; c < cnt; ++c) {
                    SDL_Rect kr{oroot.x + pad_x + c * (kw + gap_x), ry, kw, row_h};
                    bool sel = (r == osk_row && c == osk_col);
                    const std::string kl = aegis::osk::label(aegis::osk::key_at(osk_board.page, r, c), osk_board.caps);
                    bool is_accept = (kl == "Aceptar");
                    Color kbg = sel ? pal.arcade : (is_accept ? Color{22, 46, 36, 240} : pal.pill_bg);
                    Color kbd = sel ? aegis::TEXT : pal.border;
                    aegis::blit_rounded_box(ren, kr, px(8), kbg, kbd, sel ? 2 : 1, false);
                    hit_zones.push_back({kr, HZ_OSK_KEY, r * 16 + c});
                    aegis::blit_text(ren, f_tiny, kl, sel ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, kr);
                }
            }
        }

        // Small strip while the server says the PIN is off: on Home, until a button is pressed or 60 s pass.
        // The "Seguridad" row of "Estado del Sistema" (build_health) keeps warning after that.
        if (pin_banner_vis) {
            int pw = std::min(width - m.margin * 2, px(860));
            SDL_Rect pr{(width - pw) / 2, m.content_y + px(4), pw, px(34)};
            // 0.8.7: a warning (amber), not an alarm: the PIN is off by default on purpose.
            aegis::blit_rounded_box(ren, pr, px(10), Color{44, 37, 22, 235}, aegis::WARN_AMBER, 1, false);
            aegis::blit_text(ren, f_tiny, "PIN apagado: cualquiera en tu red puede controlar el equipo. Activalo en Ajustes.", aegis::TEXT, pr.x + px(14), pr.y + px(8), false, {}, pw - px(28));
        }

        // 0.8.7: the import notice outside the explorer (USB import): a small bar above the hint bar.
        if (modal != ModalKind::ROM_EXPLORER) {
            const aegis::ImportProgressUI bimp = aegis::parse_import_progress(st.import_progress_json);
            if (bimp.active || (st.arcade_importing && !bimp.present)) {
                const int bw = std::min(width - m.margin * 2, px(560));
                SDL_Rect box{m.margin, m.hint_y - px(52), bw, px(46)};
                aegis::blit_rounded_box(ren, box, px(10), pal.card_bg, pal.border, 1, false);
                aegis::blit_text(ren, f_tiny, aegis::import_progress_line(bimp), aegis::TEXT, box.x + px(12), box.y + px(6), false, {}, bw - px(24));
                if (bimp.present) {
                    SDL_Rect bar{box.x + px(12), box.y + px(30), bw - px(24), px(8)};
                    aegis::blit_rounded_box(ren, bar, px(4), pal.pill_bg, pal.border, 1, false);
                    const int fw = int(bar.w * aegis::import_fraction(bimp));
                    if (fw > px(8)) aegis::blit_rounded_box(ren, SDL_Rect{bar.x, bar.y, fw, bar.h}, px(4), pal.arcade, pal.arcade, 0, false);
                }
            }
        }

        if (!toast_msg.empty() && now < toast_until) {
            SDL_Rect tr{width - m.margin - px(280), m.hint_y + px(2), px(280), px(32)};
            aegis::blit_rounded_box(ren, tr, tr.h / 2, Color{42, 48, 59, 240}, aegis::OK_GREEN, 1, false);
            aegis::blit_text(ren, f_tiny, toast_msg, aegis::TEXT, 0, 0, true, tr);
        }

        // Launch-failure panel: title, what happened (up to 3 lines) and what to do (up to 2 lines, in the accent color).
        // The texts are translated whole before they are wrapped, because a wrapped line is not a table key.
        if (!launch_panel_title.empty() && now < launch_panel_until) {
            int pw = std::min(width - m.margin * 2, px(760));
            std::string tb1, tb2;
            const size_t per_line = size_t(std::max(20, (pw - px(48)) / std::max(1, px(8))));
            auto lines = aegis::wrap_text(aegis::i18n::tr(launch_panel_msg, tb1), per_line, 3);
            auto todo_lines = aegis::wrap_text(aegis::i18n::tr(launch_panel_todo, tb2), per_line, 2);
            int ph = px(56) + int(lines.size() + todo_lines.size()) * px(22) + (todo_lines.empty() ? 0 : px(6));
            SDL_Rect pr{(width - pw) / 2, m.content_y + px(8), pw, ph};
            aegis::blit_rounded_box(ren, pr, px(14), Color{42, 48, 59, 245}, aegis::STREAM_RED, 2, false);
            aegis::blit_text(ren, f_small, launch_panel_title, aegis::TEXT, pr.x + px(24), pr.y + px(14), false, {}, pw - px(48));
            for (size_t li = 0; li < lines.size(); ++li)
                aegis::blit_text(ren, f_tiny, lines[li], aegis::MUTED, pr.x + px(24), pr.y + px(46) + int(li) * px(22), false, {}, pw - px(48));
            for (size_t li = 0; li < todo_lines.size(); ++li)
                aegis::blit_text(ren, f_tiny, todo_lines[li], pal.arcade, pr.x + px(24), pr.y + px(52) + int(lines.size() + li) * px(22), false, {}, pw - px(48));
        }

        // LAYER 3: Iconographic Bottom Hint Bar
        int hx = m.margin;
        int hy = m.hint_y + px(4);
        // 0.8.7: the pad buttons of the hint bar in one quiet color (they were green, red, blue and grey)
        // 0.9.0 (A#8): the bar follows the LAST device used: keyboard = real key names, pad = the pad's buttons, mouse = nothing.
        {
            aegis::hint::Ctx hc;
            const bool pad_default = !kbd_seen && !mouse_last && pads_ui.physical_count() > 0;  // nothing pressed yet: a pad that is plugged in decides
            hc.dev = (pad_in_use || pad_default) ? aegis::hint::Dev::PAD : mouse_last ? aegis::hint::Dev::MOUSE : aegis::hint::Dev::KEYBOARD;
            hc.in_arcade = in_arcade;
            hc.in_game_list = (mode == ScreenMode::ARCADE_GAMES);
            hc.typing = typing_now && osk_open;
            hc.shoulder = osk_open ? std::string() : aegis::padnav::shoulder_label(pad_ctx());  // 0.9.0 R4: the bar says what LB / RB do here
            const aegis::PadFamily pf = pad_in_use ? active_family : aegis::PadFamily::XBOX;
            aegis::hint::PadNames pn;
            pn.accept = aegis::pad_button_glyph(pf, st.pad_accept);
            pn.back = aegis::pad_button_glyph(pf, st.pad_back);
            pn.mode = aegis::pad_button_glyph(pf, st.pad_mode);
            pn.menu = aegis::pad_button_glyph(pf, st.pad_menu);
            pn.search = (in_arcade && modal == ModalKind::NONE) ? pn.mode : std::string();
            const auto hints = aegis::hint::build(hc, pn);
            if (!hints.empty()) aegis::draw_keycap_glyph(ren, f_tiny, "+", aegis::MUTED, "Navegar", hx, hy, m.scale, &hx);
            for (const auto& h : hints) {
                // 0.9.0 review M4: stop when the next key would leave the screen (1024 wide, English labels).
                int tw = 0, th = 0;
                TTF_SizeUTF8(f_tiny, h.label.c_str(), &tw, &th);
                const int need = int((14 + h.glyph.size() * 9 + 30) * m.scale) + tw * 5 / 4;  // labels are Spanish here; English is a bit longer
                if (hx + need > width - m.margin) break;
                aegis::draw_keycap_glyph(ren, f_tiny, h.glyph, aegis::MUTED, h.label, hx, hy, m.scale, &hx);
            }
        }

        // 0.8.5: the drop-down list of the main settings, over the screen (the countdown and the power question stay above).
        if (main_pop.open) {
            aegis::advui::Fonts pf;
            pf.big = f_big; pf.mid = f_mid; pf.small = f_small; pf.tiny = f_tiny;
            hit_zones.clear();
            aegis::advui::draw_choice(ren, main_pop, pf, width, height, m.scale, [&](SDL_Rect r, int i) {
                hit_zones.push_back({r, HZ_CHOICE, i});
            });
        }

        // Wave 7: "the PC turns off in N s", over everything. Any button cancels it.
        if (power_cd.active) {
            aegis::advui::Fonts cf;
            cf.big = f_big; cf.mid = f_mid; cf.small = f_small; cf.tiny = f_tiny;
            aegis::advui::draw_countdown(ren, power_cd, cf, width, height, m.scale);
        }

        // 0.8.1: the question box of the power key and of Alt+F4 / Ctrl+Q, over everything.
        if ((key_ask != aegis::keymap::Ask::NONE || power_key.showing) && !shut_scr.on()) {
            const bool pq = power_key.showing || key_ask == aegis::keymap::Ask::POWER;
            const int qw = std::min(width - px(80), px(640)), qh = px(200);
            SDL_Rect qr{(width - qw) / 2, (height - qh) / 2, qw, qh};
            aegis::blit_rounded_box(ren, qr, px(16), Color{42, 48, 59, 250}, pal.primary, 2, true);
            const std::string q = pq ? std::string("Apagar el equipo?")
                                     : ("Cerrar " + (st.app_name.empty() ? std::string("la app o el juego") : st.app_name) + "?");
            aegis::blit_text(ren, f_big, q, aegis::TEXT, qr.x + px(28), qr.y + px(26), false, {}, qw - px(56));
            const std::string yes_k = aegis::pad_button_name(pad_in_use ? active_family : aegis::PadFamily::XBOX, st.pad_accept);
            aegis::blit_text(ren, f_small, "Si: " + yes_k + " o Enter", pal.arcade, qr.x + px(28), qr.y + px(96));
            aegis::blit_text(ren, f_small, "No: cualquier otro boton o Esc", aegis::MUTED, qr.x + px(28), qr.y + px(132));
            if (power_key.showing && power_key.seconds_left > 0)
                aegis::blit_text(ren, f_tiny, "Se apaga sola en " + std::to_string(power_key.seconds_left) + " s", aegis::MUTED, qr.x + qw - px(220), qr.y + px(30));
        }

        // 0.8.1: fixed "Apagando..." / "Reiniciando..." screen: it does not need the cursor, so it never looks frozen.
        if (shut_scr.on()) {
            SDL_SetRenderDrawColor(ren, 0, 0, 0, 255);
            SDL_Rect full{0, 0, width, height};
            SDL_RenderFillRect(ren, &full);
            aegis::blit_text(ren, f_big, shut_scr.title(), aegis::TEXT, width / 2 - px(140), height / 2 - px(40));
            aegis::blit_text(ren, f_small, shut_scr.note(), aegis::MUTED, width / 2 - px(260), height / 2 + px(20), false, {}, px(560));
        }

        // 0.9.0 (A#7): "Ajustar a la pantalla": the test screen covers everything (it is drawn on the real edge, not inside the margin).
        if (modal == ModalKind::FIT_TEST) {
            hit_zones.clear();
            SDL_SetRenderDrawColor(ren, 12, 14, 18, 255);
            SDL_Rect full{0, 0, width, height};
            SDL_RenderFillRect(ren, &full);
            const aegis::fit::Geometry fg = aegis::fit::geometry(width, height, fit_pct, px(56));
            auto frame = [&](const aegis::fit::Rect& r, int th, Color c) {
                SDL_SetRenderDrawColor(ren, c.r, c.g, c.b, 255);
                for (int i = 0; i < th; ++i) {
                    SDL_Rect q{r.x + i, r.y + i, std::max(1, r.w - 2 * i), std::max(1, r.h - 2 * i)};
                    SDL_RenderDrawRect(ren, &q);
                }
            };
            frame(fg.edge, std::max(4, px(5)), Color{255, 255, 255, 255});  // the real edge of the picture
            frame(fg.safe, std::max(3, px(4)), pal.arcade);                   // where the menus will stay
            const int dxs[4] = {-1, 1, 1, -1}, dys[4] = {-1, -1, 1, 1};
            SDL_SetRenderDrawColor(ren, pal.arcade.r, pal.arcade.g, pal.arcade.b, 255);
            for (int i = 0; i < 4; ++i) {  // an arrow in each corner, pointing at the corner
                const aegis::fit::Rect& a = fg.arrow[i];
                const int tx = dxs[i] < 0 ? a.x : a.x + a.w, ty = dys[i] < 0 ? a.y : a.y + a.h;
                const int cx = a.x + a.w / 2, cy = a.y + a.h / 2, hl = a.w * 6 / 10;
                for (int o = -1; o <= 1; ++o) {
                    SDL_RenderDrawLine(ren, cx + o, cy, tx + o, ty);
                    SDL_RenderDrawLine(ren, cx, cy + o, tx, ty + o);
                    SDL_RenderDrawLine(ren, tx + o, ty, tx - dxs[i] * hl + o, ty);
                    SDL_RenderDrawLine(ren, tx, ty + o, tx, ty - dys[i] * hl + o);
                }
            }
            const int y0 = fg.safe.y + std::max(px(40), fg.safe.h / 2 - px(150));
            auto ctext = [&](TTF_Font* f, const std::string& s, Color c, int y, int h) {
                aegis::blit_text(ren, f, s, c, 0, 0, true, SDL_Rect{fg.safe.x + px(60), y, std::max(1, fg.safe.w - px(120)), h});
            };
            ctext(f_big, "Ajustar a la pantalla", aegis::TEXT, y0, px(44));
            ctext(f_small, "Sube el numero hasta ver el marco de color entero y las 4 flechas.", aegis::MUTED, y0 + px(52), px(28));
            ctext(f_hero, std::to_string(fit_pct) + " %", pal.arcade, y0 + px(90), px(60));
            const int bw[3] = {px(110), px(110), px(220)};
            const char* bt[3] = {"-  Menos", "+  Mas", "Guardar"};
            const int gap = px(16);
            int bx = fg.safe.x + (fg.safe.w - (bw[0] + bw[1] + bw[2] + 2 * gap)) / 2;
            for (int i = 0; i < 3; ++i) {
                SDL_Rect br{bx, y0 + px(166), bw[i], px(44)};
                aegis::blit_rounded_box(ren, br, px(10), i == 2 ? pal.arcade : aegis::PILL_BG, pal.border, 1, false);
                hit_zones.push_back({br, HZ_FIT_BTN, i});
                aegis::blit_text(ren, f_small, bt[i], i == 2 ? aegis::DARK_TEXT : aegis::TEXT, 0, 0, true, br);
                bx += bw[i] + gap;
            }
            ctext(f_tiny, "Izquierda y derecha cambian el numero. Aceptar guarda. Atras cancela.", aegis::MUTED, y0 + px(226), px(24));
        }

        if (cursor_vis) {
            aegis::draw_virtual_cursor(ren, cursor_x, cursor_y, in_arcade ? pal.arcade : pal.primary, cursor_down);
        }

        SDL_RenderPresent(ren);
        {
            // 0.8.3: every 120 drawn frames, one line: average and worst time (ms) to draw+present, to tell a slow GPU
            // path or a vsync wait from a CPU-bound UI. The USB diagnostic saves this file.
            static int perf_n = 0;
            static double perf_sum = 0.0, perf_max = 0.0;
            const double ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - perf_t0).count();
            perf_sum += ms;
            if (ms > perf_max) perf_max = ms;
            if (++perf_n >= 120) {
                std::ofstream pf("/tmp/aegis_ui_perf.log", std::ios::app);
                pf << "renderer=" << (rinfo.name ? rinfo.name : "?") << ' ' << "frames=" << perf_n << ' ' << "avg_ms=" << (perf_sum / perf_n)
                   << ' ' << "max_ms=" << perf_max << '\n';
                perf_n = 0; perf_sum = 0.0; perf_max = 0.0;
            }
        }
        if (ui_frames < 1000) ++ui_frames;
    }

    bg_stop.store(true);
    {
        std::lock_guard<std::mutex> wl(bg_wake_mu);
    }
    bg_wake_cv.notify_all();
    if (bg_thread.joinable()) bg_thread.join();
    g_async.stop();
    aegis::clear_ui_caches();
    if (top_scrim_tex) SDL_DestroyTexture(top_scrim_tex);
    cache.clear();
    if (bg_stream_tex) SDL_DestroyTexture(bg_stream_tex);
    if (bg_arcade_tex) SDL_DestroyTexture(bg_arcade_tex);
    if (pill_red_tex) SDL_DestroyTexture(pill_red_tex);
    if (pill_blue_tex) SDL_DestroyTexture(pill_blue_tex);
    if (pill_idle_tex) SDL_DestroyTexture(pill_idle_tex);
    if (icon_btn_tex) SDL_DestroyTexture(icon_btn_tex);
    if (icon_btn_focus) SDL_DestroyTexture(icon_btn_focus);
    if (cta_red_on) SDL_DestroyTexture(cta_red_on);
    if (cta_red_off) SDL_DestroyTexture(cta_red_off);
    if (cta_blue_on) SDL_DestroyTexture(cta_blue_on);
    if (cta_blue_off) SDL_DestroyTexture(cta_blue_off);
    if (cta_sec_on) SDL_DestroyTexture(cta_sec_on);
    if (cta_sec_off) SDL_DestroyTexture(cta_sec_off);
    if (dock_panel_tex) SDL_DestroyTexture(dock_panel_tex);
    if (tile_idle_tex) SDL_DestroyTexture(tile_idle_tex);
    if (tile_red_focus) SDL_DestroyTexture(tile_red_focus);
    if (tile_blue_focus) SDL_DestroyTexture(tile_blue_focus);
    if (qr_card_tex) SDL_DestroyTexture(qr_card_tex);
    if (wheel_active_tex) SDL_DestroyTexture(wheel_active_tex);
    if (car_idle_tex) SDL_DestroyTexture(car_idle_tex);
    if (car_focus_tex) SDL_DestroyTexture(car_focus_tex);
    if (modal_bg_tex) SDL_DestroyTexture(modal_bg_tex);
    if (f_tiny) TTF_CloseFont(f_tiny);
    if (f_small) TTF_CloseFont(f_small);
    if (f_mid) TTF_CloseFont(f_mid);
    if (f_big) TTF_CloseFont(f_big);
    if (f_hero) TTF_CloseFont(f_hero);
    SDL_DestroyRenderer(ren);
    SDL_DestroyWindow(win);
    TTF_Quit();
    IMG_Quit();
    SDL_Quit();
    return 0;
}
