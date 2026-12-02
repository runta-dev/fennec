#import <Foundation/Foundation.h>
#import <IOSurface/IOSurface.h>
#import <dlfcn.h>
#import <xpc/xpc.h>
#include <stdatomic.h>
#import "bridge.h"

@interface NSObject (SimulatorBenchmark)
+ (id)sharedServiceContextForDeveloperDir:(NSString *)path error:(NSError **)error;
- (id)defaultDeviceSetWithError:(NSError **)error;
- (NSArray *)availableDevices;
- (NSUUID *)UDID;
- (id)io;
- (NSArray *)ioPorts;
- (id)descriptor;
- (void)enumerateScreensWithCompletionQueue:(dispatch_queue_t)queue completionHandler:(void (^)(NSArray *))handler;
- (IOSurfaceRef)framebufferSurface;
- (IOSurfaceRef)maskedFramebufferSurface;
- (void)registerScreenCallbacksWithUUID:(NSUUID *)uuid callbackQueue:(dispatch_queue_t)queue frameCallback:(void (^)(void))frame surfacesChangedCallback:(void (^)(IOSurfaceRef, IOSurfaceRef))surfaces propertiesChangedCallback:(void (^)(id))properties;
- (mach_port_t)lookup:(NSString *)service error:(NSError **)error;
@end

static id screen;
static IOSurfaceRef currentSurface;
static _Atomic uint64_t presentations;
static xpc_connection_t connection;
static const char *service = "com.apple.coredevice.feature.remote.hid.digitizer";

static xpc_object_t event(unsigned int usage, unsigned int state, bool barrier) {
    xpc_object_t payload = xpc_dictionary_create(NULL, NULL, 0);
    xpc_dictionary_set_uint64(payload, "usageCode", usage);
    xpc_dictionary_set_uint64(payload, "state", state);
    xpc_object_t message = xpc_dictionary_create(NULL, NULL, 0);
    xpc_dictionary_set_string(message, "messageType", "IndigoKeyboardButtonEvent");
    xpc_dictionary_set_string(message, "featureIdentifier", service);
    xpc_dictionary_set_bool(message, "isBarrier", barrier);
    xpc_dictionary_set_value(message, "payload", payload);
    xpc_release(payload);
    return message;
}

int simulator_open(const char *developer, const char *udid) {
    @autoreleasepool {
        @try {
            NSString *path = [NSString stringWithFormat:@"%s/Library/PrivateFrameworks/CoreSimulator.framework/CoreSimulator", developer];
            if (!dlopen(path.UTF8String, RTLD_NOW)) {
                if (!dlopen("/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator", RTLD_NOW)) return 1;
            }
            NSError *error = nil;
            id context = [NSClassFromString(@"SimServiceContext") sharedServiceContextForDeveloperDir:@(developer) error:&error];
            id devices = [context defaultDeviceSetWithError:&error];
            id device = nil;
            for (id candidate in [devices availableDevices]) {
                if ([[[candidate UDID] UUIDString] isEqualToString:@(udid)]) device = candidate;
            }
            if (!device) return 2;
            for (id port in [[device io] ioPorts]) {
                id descriptor = [port descriptor];
                if ([NSStringFromClass([descriptor class]) containsString:@"-SimScreen-"]) {
                    if (![descriptor framebufferSurface] && ![descriptor maskedFramebufferSurface]) continue;
                    screen = [descriptor retain];
                    break;
                }
                if (![NSStringFromClass([descriptor class]) containsString:@"-SimScreenAdapter-"]) continue;
                dispatch_semaphore_t ready = dispatch_semaphore_create(0);
                [descriptor enumerateScreensWithCompletionQueue:dispatch_get_global_queue(QOS_CLASS_USER_INTERACTIVE, 0) completionHandler:^(NSArray *screens) {
                    if (screens.count == 1) screen = [screens.firstObject retain];
                    dispatch_semaphore_signal(ready);
                }];
                if (dispatch_semaphore_wait(ready, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC))) return 3;
                if (screen) break;
            }
            if (!screen) return 4;
            dispatch_queue_attr_t attributes = dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0);
            dispatch_queue_t callbackQueue = dispatch_queue_create("com.runta.fennec.perf.frames", attributes);
            [screen registerScreenCallbacksWithUUID:[NSUUID UUID] callbackQueue:callbackQueue frameCallback:^{ atomic_fetch_add(&presentations, 1); } surfacesChangedCallback:^(IOSurfaceRef framebuffer, IOSurfaceRef masked) {
                @synchronized(screen) {
                    if (currentSurface) CFRelease(currentSurface);
                    IOSurfaceRef chosen = framebuffer ?: masked;
                    currentSurface = chosen ? (IOSurfaceRef)CFRetain(chosen) : NULL;
                }
            } propertiesChangedCallback:^(id properties) {}];
            mach_port_t port = [device lookup:@(service) error:&error];
            if (!port) return 5;
            xpc_object_t (*endpointFromPort)(mach_port_t, uint64_t, uint64_t) = dlsym(RTLD_DEFAULT, "xpc_endpoint_create_mach_port_4sim");
            void (*enableSim2Host)(xpc_connection_t) = dlsym(RTLD_DEFAULT, "xpc_connection_enable_sim2host_4sim");
            if (!endpointFromPort || !enableSim2Host) return 6;
            xpc_object_t endpoint = endpointFromPort(port, 0, 0);
            connection = xpc_connection_create_from_endpoint(endpoint);
            xpc_release(endpoint);
            enableSim2Host(connection);
            xpc_connection_set_event_handler(connection, ^(xpc_object_t message) {});
            xpc_connection_resume(connection);
            dispatch_semaphore_t ready = dispatch_semaphore_create(0);
            __block bool success = false;
            xpc_object_t message = event(0, 2, true);
            xpc_connection_send_message_with_reply(connection, message, dispatch_get_global_queue(QOS_CLASS_USER_INTERACTIVE, 0), ^(xpc_object_t reply) {
                success = xpc_get_type(reply) != XPC_TYPE_ERROR;
                dispatch_semaphore_signal(ready);
            });
            xpc_release(message);
            if (dispatch_semaphore_wait(ready, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) || !success) return 7;
            return 0;
        } @catch (NSException *exception) {
            fprintf(stderr, "%s\n", exception.description.UTF8String);
            return 8;
        }
    }
}

int simulator_key(unsigned int usage) {
    for (unsigned int state = 1; state <= 2; state++) {
        xpc_object_t message = event(usage, state, false);
        xpc_connection_send_message(connection, message);
        xpc_release(message);
    }
    return 0;
}

uint64_t simulator_presentations(void) { return atomic_load(&presentations); }

int simulator_frame(unsigned char *bytes, int capacity, int left, int top, int *width, int *height) {
    @autoreleasepool {
        @try {
            IOSurfaceRef surface;
            @synchronized(screen) { surface = currentSurface ? (IOSurfaceRef)CFRetain(currentSurface) : NULL; }
            if (!surface) {
                surface = [screen framebufferSurface] ?: [screen maskedFramebufferSurface];
                if (surface) CFRetain(surface);
            }
            if (!surface) return 1;
            if (*width == 0) *width = (int)IOSurfaceGetWidth(surface);
            if (*height == 0) *height = (int)IOSurfaceGetHeight(surface);
            if (left < 0 || top < 0 || left + *width > IOSurfaceGetWidth(surface) || top + *height > IOSurfaceGetHeight(surface) || *width * *height * 4 > capacity || IOSurfaceGetBytesPerElement(surface) != 4) { CFRelease(surface); return 2; }
            if (IOSurfaceLock(surface, kIOSurfaceLockReadOnly, NULL) != kIOReturnSuccess) { CFRelease(surface); return 3; }
            const unsigned char *base = IOSurfaceGetBaseAddress(surface);
            size_t stride = IOSurfaceGetBytesPerRow(surface);
            for (int row = 0; row < *height; row++) memcpy(bytes + row * *width * 4, base + (row + top) * stride + left * 4, *width * 4);
            IOSurfaceUnlock(surface, kIOSurfaceLockReadOnly, NULL);
            CFRelease(surface);
            return 0;
        } @catch (NSException *exception) {
            fprintf(stderr, "%s\n", exception.description.UTF8String);
            return 4;
        }
    }
}
