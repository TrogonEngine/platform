// The whole native side of a Trogon Engine iOS app. The Go code is linked
// in as a c-archive (go build -buildmode=c-archive); TrogonMain registers
// the app delegate, view and view controller classes and runs
// UIApplicationMain on this, the main thread. It does not return.
extern int TrogonMain(int argc, char *argv[]);

int main(int argc, char *argv[]) {
    return TrogonMain(argc, argv);
}
