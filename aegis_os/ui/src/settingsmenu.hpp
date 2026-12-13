#pragma once
// 0.9.0 TV-1 (A#19, A#4, A#16, A#15): the Settings menu as data.
//   6 categories, at most 12 rows each. A row has an id (never a bare number), a kind (how it is drawn), a plain
//   label and one help line. "cat" and "row" are the coordinates of the old handlers in main.cpp
//   (trigger_setting_row / open_setting_list), which still do the work: the menu only maps onto them.
// Tests: tests/test_settingsmenu.cpp. English texts: the "0.9.0 TV-1" block at the end of i18n.hpp
//   (tests/gen check in test_settingsmenu.cpp keeps both in step).

#include <string>
#include <vector>

namespace aegis {
namespace smenu {

enum class Kind { SWITCH, SLIDER, LIST, BUTTON };

struct Row {
    const char* id;
    int cat;   // old category (handlers)
    int row;   // old row (handlers)
    Kind kind;
    const char* label;
    const char* label_en;
    const char* help;
    const char* help_en;
};

constexpr int kCats = 6;
constexpr int kMaxRows = 12;  // 0.9.1: Sound has 12 (the list scrolls)

struct CatName {
    const char* es;
    const char* en;
};

inline const CatName& cat_name(int c) {
    static const CatName n[kCats] = {
        {"Imagen y pantalla", "Picture and screen"},
        {"Inicio y cursor", "Home and cursor"},
        {"Sonido, red y mandos", "Sound, network and pads"},
        {"Juegos", "Games"},
        {"Energia y sistema", "Power and system"},
        {"Hora, idioma y acceso facil", "Time, language and easy access"},
    };
    return n[c < 0 ? 0 : (c >= kCats ? kCats - 1 : c)];
}

inline const std::vector<Row>& rows(int c) {
    static const std::vector<Row> t[kCats] = {
        {
            {"theme", 0, 0, Kind::LIST, "Colores de la interfaz", "Interface colors", "Cambia los colores de todo el menu.", "Changes the colors of the whole menu."},
            {"bg_stream", 0, 1, Kind::LIST, "Fondo de Streaming", "Streaming Background", "La imagen que hay detras de Inicio.", "The picture behind Home."},
            {"bg_arcade", 0, 2, Kind::LIST, "Fondo de Arcade", "Arcade Background", "La imagen que hay detras de los juegos.", "The picture behind the games."},
            {"scale", 0, 6, Kind::SLIDER, "Tamano de letras y botones", "Size of text and buttons", "Si en la TV todo se ve chico o grande, cambia esto.", "If everything looks small or big on the TV, change this."},
            {"resolution", 1, 6, Kind::LIST, "Resolucion de la pantalla", "Screen resolution", "Solo muestra las que tu pantalla acepta.", "Shows only the ones your screen accepts."},
            {"tv_margin", 1, 9, Kind::BUTTON, "Ajustar a la pantalla", "Fit to the screen", "Abre una pantalla de prueba para que la TV no corte los bordes.", "Opens a test screen so the TV does not cut the edges."},
            {"displays", 1, 5, Kind::LIST, "Varias pantallas", "Several screens", "Con una segunda pantalla: repetir la imagen o ampliarla.", "With a second screen: repeat the picture or extend it."},
            {"hdmi720", 1, 3, Kind::SWITCH, "Video HDMI simple (720p)", "Simple HDMI video (720p)", "Activalo solo si no hay imagen o se ve mal por HDMI.", "Turn it on only if there is no picture or it looks wrong over HDMI."},
        },
        {
            {"show_qr", 0, 3, Kind::SWITCH, "QR del celular en Inicio", "Phone QR on Home", "El codigo QR para conectar el celular.", "The QR code to connect the phone."},
            {"show_clock", 0, 4, Kind::SWITCH, "Hora y direccion de red", "Time and network address", "Muestra la hora arriba en la pantalla.", "Shows the time at the top of the screen."},
            {"show_tags", 0, 5, Kind::SWITCH, "Nombre debajo de cada app", "Name under each app", "Una linea de texto bajo cada icono.", "A line of text under each icon."},
            {"apps", 0, 7, Kind::BUTTON, "Ordenar y ocultar apps", "Sort and hide apps", "Quita apps de Inicio o agrega paginas web.", "Remove apps from Home or add web pages."},
            {"cursor", 1, 0, Kind::LIST, "Cursor del mouse en pantalla", "On-screen mouse cursor", "Cuando se ve la flecha: sola, siempre o nunca.", "When the arrow shows: automatic, always or never."},
            {"cursor_speed", 1, 1, Kind::SLIDER, "Velocidad del cursor", "Cursor Speed", "Que tan rapido se mueve la flecha con el mando.", "How fast the arrow moves with the pad."},
            {"osk", 1, 4, Kind::LIST, "Teclado en pantalla", "On-screen keyboard", "Cuando sale el teclado para escribir.", "When the keyboard shows up for typing."},
            {"bg_console", 3, 4, Kind::SWITCH, "Fondo propio de cada consola", "Own background for each console", "Cada consola cambia la imagen de fondo.", "Each console changes the background picture."},
        },
        {
            {"net", 2, 0, Kind::BUTTON, "Wi-Fi y Bluetooth", "Wi-Fi and Bluetooth", "Conectar a una red o a un mando sin cable.", "Connect to a network or a wireless pad."},
            {"audio_out", 2, 1, Kind::LIST, "Salida de sonido", "Sound output", "Por donde sale el sonido: HDMI, parlantes o audifonos.", "Where the sound comes out: HDMI, speakers or headphones."},
            {"volume", 2, 2, Kind::SLIDER, "Volumen", "Volume", "El volumen de todo el equipo.", "The volume of the whole PC."},
            {"pads", 2, 4, Kind::BUTTON, "Mandos y jugadores", "Pads and players", "Quien es el jugador 1, 2... y que boton hace que.", "Who is player 1, 2... and what each button does."},
            {"pad_buttons", 1, 7, Kind::BUTTON, "Botones del mando", "Pad buttons", "Elige que boton acepta y cual vuelve atras.", "Choose which button accepts and which goes back."},
            {"net_adv", 2, 5, Kind::BUTTON, "Red: datos y prueba", "Network: details and test", "Ver la direccion, probar internet, olvidar redes.", "See the address, test the internet, forget networks."},
            {"sound", 2, 6, Kind::BUTTON, "Silenciar y probar el sonido", "Mute and test the sound", "Silencia el equipo o suena un tono de prueba.", "Mutes the PC or plays a test tone."},
            {"drivers", 4, 11, Kind::BUTTON, "Controladores de video, Wi-Fi y Bluetooth", "Video, Wi-Fi and Bluetooth drivers", "Ver que usa el equipo y que falta.", "See what the PC uses and what is missing."},
            // 0.9.1: sound input. Old coordinates cat 2, rows 7 to 10 (main.cpp: open_setting_list / trigger_setting_row).
            {"audio_in", 2, 7, Kind::LIST, "Entrada de sonido", "Sound input", "Que microfono usa el equipo.", "Which microphone the PC uses."},
            {"audio_in_vol", 2, 8, Kind::SLIDER, "Volumen de entrada", "Input volume", "Que tan fuerte se oye el microfono.", "How loud the microphone is."},
            {"audio_in_mute", 2, 9, Kind::SWITCH, "Silenciar microfono", "Mute microphone", "Lo apaga hasta que lo actives.", "Turns it off until you turn it on."},
            {"audio_in_test", 2, 10, Kind::BUTTON, "Probar microfono", "Test microphone", "Habla 3 segundos y mira la barra. No se guarda nada.", "Speak for 3 seconds and watch the bar. Nothing is saved."},
        },
        {
            {"rom_import", 3, 0, Kind::BUTTON, "Agregar juegos (web o USB)", "Add games (web or USB)", "Copia juegos desde un USB o desde el celular.", "Copies games from a USB drive or from the phone."},
            {"fps", 3, 1, Kind::SWITCH, "Velocidad original de los juegos", "Original speed of the games", "Evita que los juegos vayan mas rapido que el original.", "Stops games from running faster than the original."},
            {"covers", 3, 2, Kind::BUTTON, "Bajar caratulas de los juegos", "Download game covers", "Necesita internet. Puede tardar un rato.", "Needs internet. It can take a while."},
            {"usb_import", 3, 3, Kind::BUTTON, "Importar desde un USB", "Import from a USB drive", "Busca juegos y BIOS en el USB y los copia.", "Looks for games and BIOS files on the USB drive and copies them."},
            {"backup", 3, 5, Kind::BUTTON, "Copia de seguridad", "Backup", "Guarda o recupera partidas y ajustes en un USB.", "Saves or restores games and settings on a USB drive."},
            {"update", 3, 6, Kind::BUTTON, "Actualizar el sistema", "Update the system", "Pone una version nueva o vuelve a una anterior.", "Installs a new version or goes back to an older one."},
            {"game_adv", 3, 7, Kind::BUTTON, "Imagen y guardado en los juegos", "Picture and saving in games", "Ajustes de pantalla, guardado y retardo.", "Screen, saving and delay settings."},
            {"game_remap", 3, 8, Kind::BUTTON, "Botones dentro de los juegos", "Buttons inside games", "Cambia los botones de todos los juegos o de uno.", "Changes the buttons for all games or for one."},
        },
        {
            {"power", 4, 5, Kind::BUTTON, "Apagar o reiniciar", "Turn off or restart", "Apagar el equipo, reiniciarlo o reiniciar solo la interfaz.", "Turn the PC off, restart it, or restart only the interface."},
            {"screen_off", 1, 8, Kind::LIST, "Apagar la pantalla sin uso", "Turn the screen off when idle", "Minutos sin tocar nada antes de apagar la pantalla.", "Minutes without any press before the screen turns off."},
            {"idle_off", 4, 9, Kind::BUTTON, "Apagado solo, perfil y encendido por red", "Auto off, profile and wake over network", "El equipo se apaga solo; elige ahorro o rendimiento.", "The PC turns off by itself; choose saving or speed."},
            {"install", 4, 0, Kind::BUTTON, "Instalar en el disco del equipo", "Install on the PC disk", "Pasa AegisOS del USB al disco. Borra ese disco.", "Moves AegisOS from the USB drive to the disk. It erases that disk."},
            {"forget", 4, 1, Kind::BUTTON, "Olvidar celulares", "Forget phones", "Cambia el PIN: los celulares tienen que usar el nuevo.", "Changes the PIN: phones have to use the new one."},
            {"pin", 4, 7, Kind::SWITCH, "Pedir PIN en la web y el celular", "Ask for the PIN on web and phone", "Protege el control desde el celular y la web.", "Protects the control from the phone and the web."},
            {"diag", 4, 8, Kind::BUTTON, "Guardar informe para pedir ayuda (USB)", "Save a report to ask for help (USB)", "Crea un archivo con datos del equipo, sin claves.", "Creates a file with PC data, without passwords."},
            {"about", 4, 10, Kind::BUTTON, "Informacion y mantenimiento", "Information and maintenance", "Version, espacio, memoria, registros y USB.", "Version, space, memory, logs and USB drives."},
        },
        {
            {"tz", 6, 0, Kind::LIST, "Zona horaria", "Time zone", "Para que la hora sea la de tu ciudad.", "So the time is the one of your city."},
            {"time_fmt", 6, 1, Kind::SWITCH, "Hora de 12 o de 24 horas", "12 or 24 hour clock", "Izquierda o derecha cambia el formato.", "Left or right changes the format."},
            {"ntp", 6, 2, Kind::BUTTON, "Ajustar la hora por internet", "Set the time from the internet", "Pone la hora exacta. Necesita internet.", "Sets the exact time. Needs internet."},
            {"lang", 6, 3, Kind::SWITCH, "Idioma / Language", "Idioma / Language", "Espanol o English.", "Espanol or English."},
            {"contrast", 5, 1, Kind::SWITCH, "Mas contraste", "More contrast", "Colores mas fuertes para ver mejor.", "Stronger colors to see better."},
            {"thick_focus", 5, 2, Kind::SWITCH, "Borde grueso en lo elegido", "Thick border on the choice", "El cuadro de seleccion se ve mas grande.", "The selection box is bigger."},
            {"wizard", 4, 3, Kind::BUTTON, "Asistente de primer inicio", "First start guide", "Vuelve a abrir la guia de configuracion.", "Opens the setup guide again."},
        },
    };
    return t[c < 0 ? 0 : (c >= kCats ? kCats - 1 : c)];
}

inline int row_count(int c) { return int(rows(c).size()); }

inline const Row* row_at(int c, int i) {
    const auto& r = rows(c);
    return (i >= 0 && i < int(r.size())) ? &r[size_t(i)] : nullptr;
}

inline bool is_id(int c, int i, const char* id) {
    const Row* r = row_at(c, i);
    if (!r) return false;
    for (const char *a = r->id, *b = id; ; ++a, ++b) {
        if (*a != *b) return false;
        if (!*a) return true;
    }
}

// The row that is hidden once AegisOS runs from the disk (the install button).
inline bool skipped(int c, int i, bool install_hidden) { return install_hidden && is_id(c, i, "install"); }

// Next row in `dir` (1 or -1), wrapping, jumping over a hidden row.
inline int step_row(int c, int i, int dir, bool install_hidden) {
    const int n = row_count(c);
    int r = i;
    for (int k = 0; k < n; ++k) {
        r = ((r + dir) % n + n) % n;
        if (!skipped(c, r, install_hidden)) return r;
    }
    return i;
}

inline int first_visible(int c, bool install_hidden) { return skipped(c, 0, install_hidden) ? 1 : 0; }

// "3/12": the position in the list (hidden rows do not count).
inline std::string counter(int c, int i, bool install_hidden) {
    int pos = 0, total = 0;
    for (int k = 0; k < row_count(c); ++k) {
        if (skipped(c, k, install_hidden)) continue;
        ++total;
        if (k <= i) pos = total;
    }
    return std::to_string(pos) + "/" + std::to_string(total);
}

// How full a slider is, 0..100 (value = the current value of the setting).
inline int slider_pct(const char* id, int value) {
    int lo = 0, hi = 100;
    const std::string s(id);
    if (s == "scale") { lo = 80; hi = 130; }
    else if (s == "cursor_speed") { lo = 1; hi = 5; }
    else if (s == "tv_margin" || s == "safe_margin") { lo = 0; hi = 15; }
    if (value < lo) value = lo;
    if (value > hi) value = hi;
    return (value - lo) * 100 / (hi - lo);
}

// A#18: where the pieces of one row go, from the measured widths (no fixed pixel numbers).
// Order from the left: label, value, control (switch / slider bar / arrow). All x are relative to the row.
struct RowLayout {
    int label_max;  // widest the label may be (it is cut after that)
    int val_x;      // where the value text starts
    int val_max;    // widest the value may be
    int ctl_x;      // where the control starts (the row's right edge minus pad when there is none)
};

inline RowLayout row_layout(int row_w, int pad, int gap, int ctl_w, int label_w, int val_w) {
    RowLayout L{};
    const int right = row_w - pad;
    L.ctl_x = ctl_w > 0 ? right - ctl_w : right;
    const int right_of_val = ctl_w > 0 ? L.ctl_x - gap : right;
    int room = right_of_val - pad;
    if (room < 0) room = 0;
    int v = val_w;
    if (label_w + (v > 0 ? gap : 0) + v > room) {      // does not all fit: the value gets at most 45 %
        const int cap = room * 45 / 100;
        if (v > cap) v = cap;
    }
    L.val_max = v;
    L.label_max = room - v - (v > 0 ? gap : 0);
    if (L.label_max < 0) L.label_max = 0;
    L.val_x = right_of_val - v;
    return L;
}

// Power menu (A#3 / A#4): a list that is chosen by id, never by position.
struct PowerChoice {
    const char* id;
    const char* label;
    const char* label_en;
    bool ask;  // needs a second "are you sure" list
};

inline const std::vector<PowerChoice>& power_choices() {
    static const std::vector<PowerChoice> v = {
        {"poweroff", "Apagar el equipo", "Shut down the device", true},
        {"reboot", "Reiniciar el equipo", "Restart the PC", true},
        {"restart_ui", "Reiniciar solo la interfaz", "Restart only the interface", false},
        {"cancel", "Volver", "Back", false},
    };
    return v;
}

}  // namespace smenu
}  // namespace aegis
