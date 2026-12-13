cmake_minimum_required(VERSION 3.22)
project(mupibox_qt_guest_runner LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
find_package(Qt6 REQUIRED COMPONENTS Core Gui Qml Quick)
add_executable(mupi-qt-guest-runner main.cpp)
target_link_libraries(mupi-qt-guest-runner PRIVATE Qt6::Core Qt6::Gui Qt6::Qml Qt6::Quick)
target_compile_options(mupi-qt-guest-runner PRIVATE -Wall -Wextra -Wpedantic)
# Synthetic key injection is compiled only into developer/hardware tests.
# Production runners do not accept a test environment override.
option(MUPIBOX_QT_GUEST_TEST_HOOKS "Enable test-only Back key injection" OFF)
if(MUPIBOX_QT_GUEST_TEST_HOOKS)
    target_compile_definitions(mupi-qt-guest-runner PRIVATE MUPIBOX_QT_GUEST_TEST_HOOKS=1)
endif()