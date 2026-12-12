CXX ?= g++
CXXFLAGS ?= -std=c++17 -O2 -Wall -Wextra
SDL_CFLAGS := $(shell sdl2-config --cflags)
SDL_LIBS := $(shell sdl2-config --libs) -lSDL2_image -lSDL2_ttf -lm -lpthread

all: aegis-ui

aegis-ui: src/main.cpp $(wildcard src/*.hpp)
	$(CXX) $(CXXFLAGS) $(SDL_CFLAGS) src/main.cpp -o aegis-ui $(SDL_LIBS)
	strip --strip-unneeded aegis-ui 2>/dev/null || true

clean:
	rm -f aegis-ui
