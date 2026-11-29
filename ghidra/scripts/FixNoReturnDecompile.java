// FixNoReturnDecompile.java - clear a wrongly inferred "no return" flag on a
// function, then decompile a list of functions (creating them if the
// analyzer missed them) to one file.
//
// Why: Ghidra marks FUN_004899f8 (the game's PCG random number generator)
// as non-returning, which truncates every caller right after the call
// (script ops 0x03/0x13/0x48, the choice shuffle, FUN_00420710, ...).
//
// Usage: analyzeHeadless <proj> <name> -process IDLLOAD -noanalysis
//        -scriptPath <dir> -postScript FixNoReturnDecompile.java
//        <out.c> <noreturn_addr_to_clear|-> <addr1> <addr2> ...
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.Instruction;
import java.io.PrintWriter;

public class FixNoReturnDecompile extends GhidraScript {
    private Address addr(String s) {
        return currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(s));
    }

    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        if (args.length < 3) {
            println("usage: <out.c> <noreturn_addr|-> <addr>...");
            return;
        }
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        if (!args[1].equals("-")) {
            Function nr = currentProgram.getFunctionManager().getFunctionAt(addr(args[1]));
            if (nr == null) {
                nr = createFunction(addr(args[1]), null);
            }
            if (nr != null) {
                if (nr.hasNoReturn()) {
                    nr.setNoReturn(false);
                    println("cleared noreturn on " + nr.getName());
                }
                // the analyzer also stamps a CALL_TERMINATOR flow override on
                // every call site; clear those or the decompiler keeps truncating
                int fixed = 0;
                for (ghidra.program.model.symbol.Reference r : getReferencesTo(nr.getEntryPoint())) {
                    Instruction ins = currentProgram.getListing().getInstructionAt(r.getFromAddress());
                    if (ins != null && ins.getFlowOverride() != ghidra.program.model.listing.FlowOverride.NONE) {
                        ins.setFlowOverride(ghidra.program.model.listing.FlowOverride.NONE);
                        fixed++;
                    }
                }
                println("cleared flow overrides at " + fixed + " call sites");
            }
        }
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        for (int i = 2; i < args.length; i++) {
            Address a = addr(args[i]);
            Function f = currentProgram.getFunctionManager().getFunctionContaining(a);
            if (f == null) {
                Instruction ins = currentProgram.getListing().getInstructionAt(a);
                if (ins == null) {
                    disassemble(a);
                }
                f = createFunction(a, null);
            }
            if (f == null) {
                w.println("/* NO FUNCTION at " + args[i] + " */");
                continue;
            }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " size=0x"
                + Long.toHexString(f.getBody().getNumAddresses()) + " ===== */");
            DecompileResults res = decomp.decompileFunction(f, 120, monitor);
            if (res != null && res.decompileCompleted()) {
                w.println(res.getDecompiledFunction().getC());
            } else {
                w.println("/* DECOMPILE FAILED: " + (res == null ? "null" : res.getErrorMessage()) + " */");
            }
            w.println();
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0]);
    }
}
