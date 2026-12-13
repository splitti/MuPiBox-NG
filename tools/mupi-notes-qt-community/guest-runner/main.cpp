// Prototype native Qt Quick Community guest.
// Untrusted QML is NEVER loaded into the privileged main UI. This program
// runs under an independent OS sandbox and exchanges ONLY JSON-line SDK
// requests/responses with its trusted parent on inherited stdin/stdout FDs.
//
// No network URLs, provider secrets, native-session tokens, raw input APIs,
// filesystem abstractions or process-spawning objects are injected into QML.
#include <QGuiApplication>
#include <QQuickView>
#include <QQuickItem>
#include <QCoreApplication>
#include <QTimer>
#include <QSocketNotifier>
#include <QFileInfo>
#include <QUrl>
#include <QVariant>
#include <QVariantMap>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonParseError>
#include <QQueue>
#include <QRegularExpression>
#include <QString>
#include <QDebug>
#include <QKeyEvent>
#include <functional>
#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <fcntl.h>
#include <unistd.h>

namespace {
constexpr int maxRequestBytes = 16 * 1024;
constexpr int maxReplyBytes = 256 * 1024;
constexpr int maxPending = 16;
constexpr int controllerIntervalMs = 40;
constexpr int audioReplyPaceMs = 90; // host global 75ms per-app budget
constexpr int audioBacklogLimit = 8;
const QRegularExpression methodPattern(QStringLiteral("^[a-z][a-z0-9.-]{0,79}$"));
}

class GuestBridge : public QObject {
    Q_OBJECT
public:
    explicit GuestBridge(QQuickItem *root, QObject *parent = nullptr)
        : QObject(parent), root_(root), reader_(STDIN_FILENO, QSocketNotifier::Read, this) {
        int flags = ::fcntl(STDIN_FILENO, F_GETFL, 0);
        if (flags < 0 || ::fcntl(STDIN_FILENO, F_SETFL, flags | O_NONBLOCK) < 0)
            qFatal("Qt guest broker input cannot be made nonblocking");
        connect(&reader_, &QSocketNotifier::activated, this,
                [this](QSocketDescriptor, QSocketNotifier::Type) { readAvailable(); });
        connect(&controller_, &QTimer::timeout, this, [this]() {
            if (!controllerOutstanding_ && !controllerForbidden_) {
                if (send(QStringLiteral("guest.controller.snapshot"), {}))
                    controllerOutstanding_ = true;
            }
        });
        controller_.setInterval(controllerIntervalMs);
        controller_.start();
        audioPacer_.setSingleShot(true);
        connect(&audioPacer_, &QTimer::timeout, this,
                [this]() { pumpAudio(); });
    }

public slots:
    void sendSdkRequest(const QString &method, const QString &payloadJSON) {
        QJsonParseError error{};
        const auto doc = QJsonDocument::fromJson(payloadJSON.toUtf8(), &error);
        if (error.error != QJsonParseError::NoError || !doc.isObject()) {
            fail(QStringLiteral("Malformed SDK payload"));
            return;
        }
        const auto payload = doc.object();
        if (isRateLimitedAudio(method)) {
            if (!queueAudio(method, payload))
                fail(QStringLiteral("Audio request exceeded local guest limits"));
            return;
        }
        if (method == QStringLiteral("audio.music.stop") ||
            method == QStringLiteral("audio.sample.stop"))
            discardQueuedAudio(method);
        if (!send(method, payload))
            fail(QStringLiteral("SDK request rejected by local guest limits"));
    }

    void requestExit() {
        if (!exiting_) {
            exiting_ = true;
            controller_.stop();
            audioPacer_.stop();
            delayedAudio_.clear();
            send(QStringLiteral("app.exit"), {});
            QTimer::singleShot(80, QCoreApplication::instance(), &QCoreApplication::quit);
        }
    }

private:
    QQuickItem *root_;
    QSocketNotifier reader_;
    QTimer controller_;
    QTimer audioPacer_;
    struct AudioRequest {
        QString method;
        QJsonObject payload;
        int retries = 0;
    };
    QQueue<AudioRequest> delayedAudio_;
    AudioRequest activeAudio_;
    bool audioOutstanding_ = false;
    QByteArray inputBuffer_;
    QQueue<QString> pending_;
    bool controllerOutstanding_ = false;
    bool controllerForbidden_ = false;
    int consecutiveControllerSuccesses_ = 0;
    bool exiting_ = false;

    static bool isRateLimitedAudio(const QString &method) {
        return method == QStringLiteral("audio.music.play") ||
               method == QStringLiteral("audio.music.prepare") ||
               method == QStringLiteral("audio.sample.play") ||
               method == QStringLiteral("audio.sample.prepare") ||
               method == QStringLiteral("audio.note") ||
               method == QStringLiteral("audio.chord");
    }

    // A single in-flight audio start avoids bunching many QML-generated
    // effects behind an expensive WAV decode and then hitting the host's
    // existing 75ms per-app rate gate. The 90ms interval begins AFTER the
    // host replies, not after the request was sent.
    bool queueAudio(const QString &method, const QJsonObject &payload) {
        if (exiting_) return false;
        if (method == QStringLiteral("audio.music.play")) {
            // Old queued title/level tracks are superseded by the newest
            // music transition. Never start obsolete music after victory.
            QQueue<AudioRequest> retained;
            for (const auto &item : delayedAudio_) {
                if (item.method != QStringLiteral("audio.music.play"))
                    retained.enqueue(item);
            }
            delayedAudio_ = retained;
        }
        if (delayedAudio_.size() >= audioBacklogLimit) {
            if (method != QStringLiteral("audio.music.play"))
                return true; // Drop a stale transient FX under overload.
            // Keep the latest music transition even when effects flood.
            delayedAudio_.dequeue();
        }
        delayedAudio_.enqueue(AudioRequest{method,payload,0});
        pumpAudio();
        return true;
    }

    void discardQueuedAudio(const QString &stopMethod) {
        QQueue<AudioRequest> retained;
        for (const auto &item : delayedAudio_) {
            const bool music = item.method.startsWith(QStringLiteral("audio.music."));
            if (stopMethod == QStringLiteral("audio.music.stop") && music)
                continue;
            if (stopMethod == QStringLiteral("audio.sample.stop") && !music)
                continue;
            retained.enqueue(item);
        }
        delayedAudio_ = retained;
    }

    void pumpAudio() {
        if (exiting_ || audioOutstanding_ || audioPacer_.isActive() ||
            delayedAudio_.isEmpty()) return;
        if (pending_.size() >= maxPending-3) {
            audioPacer_.start(40);
            return;
        }
        activeAudio_ = delayedAudio_.dequeue();
        audioOutstanding_ = true;
        if (!send(activeAudio_.method, activeAudio_.payload)) {
            audioOutstanding_ = false;
            fail(QStringLiteral("Could not flush bounded audio SDK request"));
        }
    }

    void fail(const QString &message) {
        qCritical().noquote() << "QT_GUEST_BROKER_ERROR:" << message;
        controller_.stop();
        QCoreApplication::exit(4);
    }

    bool send(const QString &method, const QJsonObject &payload) {
        if (exiting_ && method != QStringLiteral("app.exit")) return false;
        if (!methodPattern.match(method).hasMatch() || pending_.size() >= maxPending) return false;
        QJsonObject request;
        request.insert(QStringLiteral("method"), method);
        request.insert(QStringLiteral("payload"), payload);
        QByteArray packet = QJsonDocument(request).toJson(QJsonDocument::Compact);
        if (packet.size() > maxRequestBytes) return false;
        packet.append('\n');
        // Preserve wire-order. The Go broker returns replies in precisely
        // the same order and does not accept spoofed app/session identities.
        pending_.enqueue(method);
        const char *data = packet.constData();
        qsizetype remaining = packet.size();
        while (remaining > 0) {
            const auto n = ::write(STDOUT_FILENO, data, size_t(remaining));
            if (n > 0) { data += n; remaining -= n; continue; }
            if (n == -1 && errno == EINTR) continue;
            return false;
        }
        return true;
    }

    void readAvailable() {
        char chunk[4096];
        bool endOfStream = false;
        for (;;) {
            const ssize_t n = ::read(STDIN_FILENO, chunk, sizeof(chunk));
            if (n > 0) {
                inputBuffer_.append(chunk, qsizetype(n));
                if (inputBuffer_.size() > maxReplyBytes + 1024) {
                    fail(QStringLiteral("Oversized SDK reply"));
                    return;
                }
                continue;
            }
            if (n == 0) {
                endOfStream = true;
                reader_.setEnabled(false);
                break;
            }
            if (n == -1 && errno == EINTR) continue;
            if (n == -1 && (errno == EAGAIN || errno == EWOULDBLOCK)) break;
            fail(QStringLiteral("SDK reply pipe read failure"));
            return;
        }
        for (;;) {
            const auto index = inputBuffer_.indexOf('\n');
            if (index < 0) break;
            QByteArray line = inputBuffer_.left(index);
            inputBuffer_.remove(0, index + 1);
            if (line.size() > maxReplyBytes) {
                fail(QStringLiteral("SDK reply over limit"));
                return;
            }
            processReply(line);
        }
        // The trusted Go broker closes the pipe after answering app.exit.
        // Process buffered replies BEFORE treating EOF as a failure.
        if (endOfStream) {
            if (exiting_ && pending_.isEmpty()) QCoreApplication::quit();
            else fail(QStringLiteral("Trusted IPC broker disconnected unexpectedly"));
        }
    }

    void processReply(const QByteArray &line) {
        if (pending_.isEmpty()) {
            fail(QStringLiteral("Unsolicited SDK reply"));
            return;
        }
        QJsonParseError error{};
        const auto result = QJsonDocument::fromJson(line, &error);
        if (error.error != QJsonParseError::NoError || !result.isObject()) {
            fail(QStringLiteral("Malformed SDK reply"));
            return;
        }
        const auto response = result.object();
        const auto status = response.value(QStringLiteral("status")).toInt(0);
        const auto body = response.value(QStringLiteral("body")).toObject();
        if (status < 100 || status > 599) {
            fail(QStringLiteral("Invalid SDK status"));
            return;
        }
        const QString method = pending_.dequeue();
        if (method == QStringLiteral("guest.controller.snapshot")) {
            controllerOutstanding_ = false;
            if (status == 429) {
                // 429 is backpressure, NOT revocation. Timer coalescing on
                // heavily loaded Pi 4 can produce two sub-25ms requests.
                // Reduce poll frequency temporarily; do not drop the gamepad.
                consecutiveControllerSuccesses_ = 0;
                controller_.setInterval(55);
                return;
            }
            if (status != 200) {
                qWarning().noquote() << "QT_GUEST_CONTROLLER_REVOKED status=" << status;
                controllerForbidden_ = true;
                controller_.stop();
                QVariantMap disconnected{{QStringLiteral("connected"), false}};
                QMetaObject::invokeMethod(root_, "receiveController",
                                          Q_ARG(QVariant, disconnected));
                return;
            }
            // Return to the low-latency 40ms cadence only after one
            // sustained clean interval; no oscillation on transient load.
            if (++consecutiveControllerSuccesses_ >= 25 &&
                controller_.interval() != controllerIntervalMs)
                controller_.setInterval(controllerIntervalMs);
            // Never pass device names or any future host fields to QML.
            QVariantMap buttons;
            for (const auto *name : {"connected","bluetooth","left","right","up",
                                     "down","jump","music","start","sprint","mute"}) {
                const auto key = QString::fromLatin1(name);
                buttons.insert(key, body.value(key).toBool(false));
            }
            if (!QMetaObject::invokeMethod(root_, "receiveController",
                                           Q_ARG(QVariant, buttons)))
                fail(QStringLiteral("QML controller receiver missing"));
            return;
        }
        if (isRateLimitedAudio(method)) {
            bool retryMusic = false;
            if (status == 429 && !exiting_ &&
                method == QStringLiteral("audio.music.play") &&
                activeAudio_.retries < 1) {
                // A 429 can still occur if the previous native session used
                // the app-wide limiter. Retry music once after cooldown;
                // never replay a superseded or stopped soundtrack.
                bool superseded = false;
                for (const auto &item : delayedAudio_)
                    if (item.method == QStringLiteral("audio.music.play"))
                        superseded = true;
                if (!superseded) {
                    auto retry = activeAudio_;
                    retry.retries++;
                    delayedAudio_.prepend(retry);
                    retryMusic = true;
                }
            }
            audioOutstanding_ = false;
            activeAudio_ = AudioRequest{};
            audioPacer_.start(audioReplyPaceMs);
            if (retryMusic) return; // Forward only the eventual final result.
        }
        if (method == QStringLiteral("app.exit")) {
            QCoreApplication::quit();
            return;
        }
        const QByteArray rawBody = QJsonDocument(body).toJson(QJsonDocument::Compact);
        // Always dispatch full SDK result to guest QML; the adapter chooses
        // which replies to use. No admin tokens ever cross this channel.
        QMetaObject::invokeMethod(root_, "sdkReply",
            Q_ARG(QVariant, QVariant(method)),
            Q_ARG(QVariant, QVariant(status)),
            Q_ARG(QVariant, QVariant(QString::fromUtf8(rawBody))));
    }
};

// The host owns Back/Escape before the guest's QML Keys handlers can
// swallow it. Parent-side process cancellation is an additional emergency
// exit if the whole QML event loop stops responding.
class GuestWindow : public QQuickView {
public:
    std::function<void()> hostBack;
protected:
    void keyPressEvent(QKeyEvent *event) override {
        if (event->key() == Qt::Key_Escape || event->key() == Qt::Key_Back) {
            event->accept();
            if (hostBack) hostBack();
            return;
        }
        QQuickView::keyPressEvent(event);
    }
};

int main(int argc, char *argv[]) {
    QGuiApplication application(argc, argv);
    // Only the trusted parent selects volume. It is never read from the
    // untrusted app manifest or an arbitrary QML-provided system setting.
    if (argc != 2 && argc != 4) {
        qCritical() << "usage: mupi-qt-guest-runner [--volume 0..100] /app/Game.qml";
        return 2;
    }
    int initialVolume = 0;
    if (argc == 4) {
        if (QString::fromLocal8Bit(argv[1]) != QStringLiteral("--volume")) {
            qCritical() << "invalid guest volume option";
            return 2;
        }
        bool parsed = false;
        initialVolume = QString::fromLocal8Bit(argv[2]).toInt(&parsed);
        if (!parsed || initialVolume < 0 || initialVolume > 100) {
            qCritical() << "guest volume is outside 0..100";
            return 2;
        }
    }
    const QString entry = QString::fromLocal8Bit(argv[argc-1]);
    if (!QFileInfo(entry).isFile() || !entry.endsWith(QStringLiteral(".qml"))) {
        qCritical() << "invalid guest QML entry";
        return 2;
    }

    GuestWindow window;
    window.setResizeMode(QQuickView::SizeRootObjectToView);
    window.setSource(QUrl::fromLocalFile(entry));
    if (window.status() != QQuickView::Ready || !window.rootObject()) {
        qCritical() << "Could not load guest QML";
        return 3;
    }
    window.resize(800, 480);
    auto *root = window.rootObject();
    root->setProperty("effectiveVolume", initialVolume); // silent by default
    GuestBridge bridge(root, &window);
    window.hostBack = [&bridge]() { bridge.requestExit(); };
    if (!QObject::connect(root, SIGNAL(sdkRequest(QString,QString)),
                          &bridge, SLOT(sendSdkRequest(QString,QString)))) {
        qCritical() << "Guest QML must define sdkRequest(string,string)";
        return 3;
    }
    if (!QObject::connect(root, SIGNAL(exitRequested()),
                          &bridge, SLOT(requestExit()))) {
        qCritical() << "Guest QML must define exitRequested()";
        return 3;
    }
    // setSource() completes the QML component BEFORE the signal links above
    // exist. Trigger post-connect startup explicitly or the first SDK event
    // (typically title music) can vanish without a protocol error.
    if (root->metaObject()->indexOfMethod("beginSession()") >= 0 &&
        !QMetaObject::invokeMethod(root, "beginSession")) {
        qCritical() << "Failed to start QML session after SDK connection";
        return 3;
    }
    window.show();
#ifdef MUPIBOX_QT_GUEST_TEST_HOOKS
    // Only the opt-in test build can inject this synthetic host Back key.
    // The event enters GuestWindow BEFORE third-party QML receives Keys.
    if (qEnvironmentVariableIsSet("MUPI_QT_GUEST_TEST_BACK")) {
        QTimer::singleShot(180, &window, [&window]() {
            QKeyEvent back(QEvent::KeyPress, Qt::Key_Escape, Qt::NoModifier);
            QCoreApplication::sendEvent(&window, &back);
        });
    }
#endif
    return application.exec();
}

#include "main.moc"